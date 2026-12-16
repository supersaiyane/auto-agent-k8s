//go:build kindsafety

package kube

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscaling "k8s.io/api/autoscaling/v2"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/supersaiyane/auto-agent-k8s/internal/events"
	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
)

// Only run via the disposable cluster launcher. The API objects are real,
// while a metrics callback places the change precisely between reads.
func TestKindReview(t *testing.T) {
	path, uid := os.Getenv("KUBECONFIG"), os.Getenv("REVIEW_UID")
	port, err := strconv.ParseUint(os.Getenv("SAFETY_PORT"), 10, 16)
	if path == "" || uid == "" || err != nil || port == 0 {
		t.Fatal("use ./run.sh 43")
	}
	raw, err := clientcmd.LoadFromFile(path)
	if err != nil || raw.CurrentContext != "kind-"+os.Getenv("REVIEW_CLUSTER") {
		t.Fatal("wrong private kind context")
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Timeout = 10 * time.Second
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	ns, err := k.CoreV1().Namespaces().Get(ctx, "review-fixture", meta.GetOptions{})
	if err != nil || string(ns.UID) != uid {
		t.Fatal("review namespace identity mismatch")
	}
	t.Run("ISS-126", func(t *testing.T) { reviewScale(t, k) })
	t.Run("ISS-127", func(t *testing.T) {
		secret, err := k.CoreV1().Secrets("auto-agent").Get(ctx, "auto-agent-secrets", meta.GetOptions{})
		if err != nil || len(secret.Data["INTERNAL_TOKEN"]) == 0 {
			t.Fatal("missing disposable event credential")
		}
		reviewAudit(t, "http://127.0.0.1:"+os.Getenv("SAFETY_PORT"), string(secret.Data["INTERNAL_TOKEN"]))
		pods, err := k.CoreV1().Pods("auto-agent").List(ctx, meta.ListOptions{LabelSelector: "app=auto-agent-controller"})
		if err != nil || len(pods.Items) == 0 {
			t.Fatal("no controller pods")
		}
		for _, p := range pods.Items {
			data, err := k.CoreV1().Pods("auto-agent").GetLogs(p.Name, &core.PodLogOptions{Container: "agent"}).DoRaw(ctx)
			if err != nil || len(data) == 0 || strings.Contains(string(data), reviewMarker) {
				t.Fatal("controller logs unavailable or unmasked")
			}
		}
		t.Log("verified controller logs, event exports and local audit JSONL")
	})
}

func reviewScale(t *testing.T, k kubernetes.Interface) {
	t.Helper()
	for _, name := range []string{"up", "down", "limit"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			ns := "review-" + name
			if _, err := k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}}, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			api := k.AppsV1().Deployments(ns)
			labels := map[string]string{"app": "review"}
			d := &appsv1.Deployment{ObjectMeta: meta.ObjectMeta{Name: "review", Namespace: ns}, Spec: appsv1.DeploymentSpec{
				Replicas: new(int32(3)), Paused: true, Selector: &meta.LabelSelector{MatchLabels: labels},
				Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: labels}, Spec: core.PodSpec{Containers: []core.Container{{Name: "review", Image: "busybox:1.36"}}}},
			}}
			before, err := api.Create(ctx, d, meta.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			deps, _ := newTestDeps(t)
			deps.Client = k
			p := deps.Policy()
			p.FixNamespaces, p.FixCeiling, p.WatchNamespaces = policy.NamespaceSet(ns), policy.NamespaceSet(ns), policy.NamespaceSet(ns)
			rec := events.NewRecorder(10)
			deps.Recorder = rec
			cpu := .9
			if name == "down" {
				cpu = .1
			}
			reason := "HPA now controls"
			deps.Metrics = &changingMetrics{mockMetrics: mockMetrics{cpu: cpu}, change: func() {
				if name == "limit" {
					reason = "current replica limits"
					updated := *p
					updated.MaxReplicas = 3
					deps.Policies = policy.Static(&updated)
					return
				}
				hpa := &autoscaling.HorizontalPodAutoscaler{ObjectMeta: meta.ObjectMeta{Name: "review", Namespace: ns}, Spec: autoscaling.HorizontalPodAutoscalerSpec{
					MinReplicas: new(int32(3)), MaxReplicas: 3, ScaleTargetRef: autoscaling.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "review"},
				}}
				if _, err := k.AutoscalingV2().HorizontalPodAutoscalers(ns).Create(ctx, hpa, meta.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}}
			EvaluateAndScale(ctx, deps)
			after, err := api.Get(ctx, "review", meta.GetOptions{})
			if err != nil || after.UID != before.UID || after.Generation != before.Generation || *after.Spec.Replicas != 3 || after.Annotations[annoLastScaleUp] != "" || after.Annotations[annoLastScaleDown] != "" {
				t.Fatal("unexpected Deployment change")
			}
			audit := rec.Recent(0)
			if len(audit) != 1 || audit[0].Result != "blocked" || !strings.Contains(audit[0].Message, reason) {
				t.Fatalf("missing blocked audit for %s", reason)
			}
		})
	}
}

const reviewMarker = "synthetic-review-127"

func reviewAudit(t *testing.T, base, token string) {
	t.Helper()
	hc := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer hc.CloseIdleConnections()
	f := events.NewForwarder(base, token, "review-node", hc)
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	deps, _ := newTestDeps(t)
	deps.Recorder = f
	deps.AuditLog = NewAuditLog(path)
	auditAction(deps, "review", "default", "review-fixture", "", "Review127", "blocked", "review-proof password="+reviewMarker)
	deps.AuditLog.Close()
	data, err := os.ReadFile(path)
	if err != nil || !safeReview(data) {
		t.Fatal("audit JSONL missing or unmasked")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for {
		if n, err := f.Flush(ctx); err == nil && n == 1 {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("controller did not accept the synthetic event")
		}
		time.Sleep(time.Second)
	}
	for _, endpoint := range []string{"/api/events?limit=500&type=audit", events.IngestPath} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		credential := "e2e-safety"
		if endpoint == events.IngestPath {
			credential = token
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		var records []events.Event
		if err != nil || closeErr != nil || resp.StatusCode != http.StatusOK || json.Unmarshal(body, &records) != nil || !safeReview(body) {
			t.Fatalf("invalid or unmasked %s response, HTTP %d", endpoint, resp.StatusCode)
		}
		found := false
		for _, e := range records {
			if e.Reason == "Review127" && e.Result == "blocked" && safeReview([]byte(e.Message)) {
				found = true
			}
		}
		if !found {
			t.Fatal("missing redacted audit event")
		}
	}
}

func safeReview(b []byte) bool {
	return strings.Contains(string(b), "review-proof password=[redacted]") && !strings.Contains(string(b), reviewMarker)
}

func TestSafetyReviewOffline(t *testing.T) {
	reviewScale(t, fake.NewSimpleClientset())
	var batch []events.Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err := json.NewEncoder(w).Encode(batch); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	reviewAudit(t, srv.URL, "demo")
}

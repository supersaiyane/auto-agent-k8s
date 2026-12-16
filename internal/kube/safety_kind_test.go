//go:build kindsafety

package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/supersaiyane/auto-agent-k8s/internal/events"
)

// Read-only evidence collector. The shell owns cluster and fixture lifetimes.
func TestKindSafetyEvidence(t *testing.T) {
	var c safetyCase
	for _, tc := range safetyCases {
		if tc.name == os.Getenv("SAFETY_CASE") {
			c = tc
		}
	}
	port, err := strconv.ParseUint(os.Getenv("SAFETY_PORT"), 10, 16)
	if c.name == "" || err != nil || port == 0 || os.Getenv("KUBECONFIG") == "" {
		t.Fatal("use make e2e-safety")
	}
	raw, err := os.ReadFile(os.Getenv("SAFETY_POD"))
	if err != nil {
		t.Fatal(err)
	}
	var before corev1.Pod
	if err = json.Unmarshal(raw, &before); err != nil || before.Name != c.pod() || before.UID == "" || before.Namespace != c.namespace {
		t.Fatalf("invalid fixture for %s: %v", c.name, err)
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Timeout = 10 * time.Second
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	hc := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer hc.CloseIdleConnections()
	var stable time.Time
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+os.Getenv("SAFETY_PORT")+"/api/events?type=audit&limit=500", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer e2e-safety")
		response, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var records []events.Event
		err = json.NewDecoder(response.Body).Decode(&records)
		if closeErr := response.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("audit HTTP %d: %v", response.StatusCode, err)
		}
		seen, err := c.audit(records)
		if err != nil {
			t.Fatal(err)
		}
		current, err := client.CoreV1().Pods(c.namespace).Get(ctx, c.pod(), metav1.GetOptions{})
		gone, err := c.observe(&before, current, err)
		if err != nil {
			t.Fatal(err)
		}
		if seen && (c.name != "repair" || gone) {
			if stable.IsZero() {
				stable = time.Now()
			}
			if time.Since(stable) >= 10*time.Second {
				break
			}
		} else if !stable.IsZero() {
			t.Fatal("evidence disappeared during observation")
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for %s, audit=%v absent=%v", c.name, seen, gone)
		case <-time.After(2 * time.Second):
		}
	}
	if c.name == "dry-run" {
		cm, err := client.CoreV1().ConfigMaps("auto-agent").Get(ctx, budgetConfigMap, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if cm.Data[budgetKey] != "" {
			t.Fatal("preview spent live policy capacity")
		}
	}
	t.Logf("%s: confirmed %s audit and pod state", c.name, c.result)
}

// Only a NotFound response proves absence. A timeout or RBAC denial does not.
func (c safetyCase) observe(before, current *corev1.Pod, err error) (bool, error) {
	if apierrors.IsNotFound(err) && c.name == "repair" {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if current == nil || current.UID != before.UID {
		return false, fmt.Errorf("fixture missing or replaced")
	}
	if c.name != "repair" {
		if current.DeletionTimestamp != nil {
			return false, fmt.Errorf("unexpected deletion")
		}
		expected := before.Spec.DeepCopy()
		// Allow the scheduler to bind a newly created pod once.
		if expected.NodeName == "" {
			expected.NodeName = current.Spec.NodeName
		}
		if !apiequality.Semantic.DeepEqual(*expected, current.Spec) {
			return false, fmt.Errorf("unexpected pod spec change")
		}
	}
	return false, nil
}

func TestSafetyPodEvidence(t *testing.T) {
	before := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: "fixture"}}
	dry, repair := safetyCase{name: "dry-run"}, safetyCase{name: "repair"}
	absent := apierrors.NewNotFound(corev1.Resource("pods"), "fixture")
	if gone, err := repair.observe(before, nil, absent); !gone || err != nil {
		t.Fatalf("missing repair evidence: %v", err)
	}
	if _, err := dry.observe(before, nil, absent); err == nil {
		t.Fatal("dry-run accepted disappearance")
	}
	if _, err := repair.observe(before, nil, context.DeadlineExceeded); err == nil {
		t.Fatal("timeout treated as deletion")
	}
	current := before.DeepCopy()
	current.Spec.NodeName = "worker"
	if _, err := dry.observe(before, current, nil); err != nil {
		t.Fatal(err)
	}
	current.Spec.HostNetwork = true
	if _, err := dry.observe(before, current, nil); err == nil {
		t.Fatal("accepted spec drift")
	}
	current = before.DeepCopy()
	current.UID = "replacement"
	if _, err := repair.observe(before, current, nil); err == nil {
		t.Fatal("accepted replacement")
	}
	current = before.DeepCopy()
	now := metav1.Now()
	current.DeletionTimestamp = &now
	if _, err := dry.observe(before, current, nil); err == nil {
		t.Fatal("accepted pending deletion")
	}
}

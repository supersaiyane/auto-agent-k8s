package kube

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
	"github.com/supersaiyane/auto-agent-k8s/internal/events"
	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
)

// The live kind runner uses the same cases and audit assertions as this
// in-process test. A surviving pod by itself never proves a gate decision.
type safetyCase struct {
	name, namespace, result, detail string
}

var safetyCases = []safetyCase{
	{"dry-run", "default", "simulated", "WOULD deleted pod"},
	{"policy", "default", "blocked", "turns off pod restarts"},
	{"scope", "outside", "suggested", "outside the fix scope"},
	{"repair", "default", "success", ""},
	{"rbac", "denied", "failed", "forbidden"},
	{"corrupt", "default", "blocked", "invalid policy budget"},
	{"missing", "default", "blocked", "cannot read policy budget"},
}

func (c safetyCase) pod() string { return "safety-" + c.name }

func (c safetyCase) audit(records []events.Event) (bool, error) {
	matches := 0
	for _, e := range records {
		if e.Type != events.Audit || e.Namespace != c.namespace || e.Pod != c.pod() || e.Action != "delete_pod" {
			continue
		}
		matches++
		if e.Reason != "CrashLoopBackOff" || e.Result != c.result || !strings.Contains(e.Message, c.detail) ||
			(c.result == "simulated" && strings.Contains(e.Message, "blocked")) {
			return false, fmt.Errorf("unexpected audit for %s: %s %s %s", c.name, e.Reason, e.Result, e.Message)
		}
	}
	if matches > 1 {
		return false, fmt.Errorf("%s: %d delete decisions", c.name, matches)
	}
	return matches == 1, nil
}

func TestSafetyMatrix(t *testing.T) {
	for _, c := range safetyCases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			d, kc := newHandlerTestDeps(t)
			openGuardrails(d)
			rec := events.NewRecorder(50)
			d.Recorder = rec
			p := testPolicy()
			p.WatchNamespaces = policy.NamespaceSet("default", "outside", "denied")
			p.FixNamespaces = policy.NamespaceSet("default", "denied")
			p.FixCeiling = p.FixNamespaces
			if c.name == "dry-run" {
				p.Mode = policy.DryRun
			}
			d.Policies = policy.Static(p)
			ledger := budgetClient()
			d.PolicyBudget = NewPolicyBudget(ledger, "agent")
			switch c.name {
			case "policy":
				d.CRDStore.Update("default", []crd.Policy{crdPolicy("deny", func(pol *crd.Policy) { v := false; pol.RestartStuckPods = &v })})
			case "dry-run", "missing", "corrupt":
				d.CRDStore.Update("default", []crd.Policy{crdPolicy("cap", func(pol *crd.Policy) { pol.MaxActionsPerHour = 1 })})
				if c.name == "missing" {
					ledger = fake.NewSimpleClientset()
					d.PolicyBudget = NewPolicyBudget(ledger, "agent")
				}
				if c.name == "corrupt" {
					maps := ledger.CoreV1().ConfigMaps("agent")
					cm, err := maps.Get(ctx, budgetConfigMap, metav1.GetOptions{})
					if err != nil {
						t.Fatal(err)
					}
					cm.Data = map[string]string{budgetKey: "invalid"}
					if _, err = maps.Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
						t.Fatal(err)
					}
				}
			case "rbac":
				kc.PrependReactor("delete", "pods", func(a kt.Action) (bool, runtime.Object, error) {
					return true, nil, apierrors.NewForbidden(corev1.Resource("pods"), c.pod(), errors.New("permission revoked"))
				})
			}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: c.pod(), Namespace: c.namespace, Labels: map[string]string{"app": "api"}},
				Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "busybox:1.36"}}},
				Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "app", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}}}
			pods := kc.CoreV1().Pods(c.namespace)
			if _, err := pods.Create(ctx, pod, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			kc.ClearActions()
			ledger.ClearActions()
			for range 2 {
				handlePodUpdate(ctx, d, pod, pod)
			}
			if ok, err := c.audit(rec.Recent(50)); err != nil || !ok {
				t.Fatalf("expected one matching audit, got %v: %v", ok, err)
			}
			attempts := 0
			for _, a := range kc.Actions() {
				if a.Matches("delete", "pods") {
					attempts++
				}
			}
			want := 0
			if c.name == "repair" || c.name == "rbac" {
				want = 1
			}
			if attempts != want {
				t.Fatalf("got %d delete attempts, want %d", attempts, want)
			}
			_, err := pods.Get(ctx, c.pod(), metav1.GetOptions{})
			if c.name == "repair" {
				if !apierrors.IsNotFound(err) {
					t.Fatalf("expected deletion, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			for _, a := range ledger.Actions() {
				if a.GetVerb() != "get" {
					t.Fatalf("unexpected ledger write: %s", a.GetVerb())
				}
			}
		})
	}
}

func TestSafetyEvidenceRejectsFalsePasses(t *testing.T) {
	c := safetyCases[0]
	valid := events.Event{Type: events.Audit, Namespace: c.namespace, Pod: c.pod(), Reason: "CrashLoopBackOff", Action: "delete_pod", Result: "simulated", Message: "_Dry-run_: WOULD deleted pod."}
	for _, tc := range []struct {
		name   string
		change func(*events.Event)
	}{
		{"unrelated", func(e *events.Event) { e.Pod += "x" }},
		{"other namespace", func(e *events.Event) { e.Namespace = "other" }},
		{"incident only", func(e *events.Event) { e.Type = events.Incident }},
		{"policy masked dry-run", func(e *events.Event) { e.Message += " but blocked by CRD policy" }},
		{"unexpected success", func(e *events.Event) { e.Result = "success" }},
		{"wrong reason", func(e *events.Event) { e.Reason = "OOMKilled" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := valid
			tc.change(&e)
			if matched, err := c.audit([]events.Event{e}); err == nil && matched {
				t.Fatal("accepted invalid evidence")
			}
		})
	}
	if _, err := c.audit([]events.Event{valid, valid}); err == nil {
		t.Fatal("accepted duplicate decisions")
	}
}

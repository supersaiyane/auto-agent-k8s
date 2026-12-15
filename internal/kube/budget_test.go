package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
)

func TestBudgetLastSlotAcrossAgents(t *testing.T) {
	kc := budgetClient()
	agent := func() *Deps {
		d, _ := newTestDeps(t)
		d.PolicyBudget = NewPolicyBudget(kc, "agent")
		d.CRDStore.Update("default", []crd.Policy{crdPolicy("cap", func(p *crd.Policy) { p.MaxActionsPerHour = 1 })})
		return d
	}
	first, second := agent(), agent()
	m := mutation{Namespace: "default", Labels: map[string]string{"app": "api"}, ActionType: "scale_up", Apply: func() error { return nil }}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan gateOutcome, 1)
	slow := m
	slow.Apply = func() error { close(entered); <-release; return nil }
	go func() { out, _ := applyMutation(context.Background(), first, slow); done <- out }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("first write never began")
	}
	out, msg := applyMutation(context.Background(), second, m)
	close(release)
	if <-done != gateApplied {
		t.Fatal("first write failed")
	}
	if out != gateBlocked {
		t.Errorf("second agent spent the same slot: %v %s", out, msg)
	}
	if out, msg := applyMutation(context.Background(), agent(), m); out != gateBlocked {
		t.Errorf("restart lost the reservation: %v %s", out, msg)
	}
}

func budgetClient() *fake.Clientset {
	return fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "agent", Name: budgetConfigMap, ResourceVersion: "1"}})
}

func cappedAgent(t *testing.T, kc *fake.Clientset) (*Deps, mutation) {
	t.Helper()
	d, _ := newTestDeps(t)
	d.Now = func() time.Time { return testNow }
	d.PolicyBudget = NewPolicyBudget(kc, "agent")
	d.CRDStore.Update("default", []crd.Policy{crdPolicy("cap", func(p *crd.Policy) { p.MaxActionsPerHour = 1 })})
	return d, mutation{Namespace: "default", Labels: map[string]string{"app": "api"}, ActionType: "scale_up", Apply: func() error { t.Fatal("unexpected workload write"); return nil }}
}

func TestBudgetConflictRechecksLastSlot(t *testing.T) {
	kc := budgetClient()
	d, m := cappedAgent(t, kc)
	reads, writes := 0, 0
	kc.PrependReactor("get", "configmaps", func(kt.Action) (bool, runtime.Object, error) {
		reads++
		if reads == 1 {
			return false, nil, nil
		}
		return true, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{ResourceVersion: "2"}, Data: map[string]string{budgetKey: fmt.Sprintf(`{"default/cap":[%d]}`, testNow.UnixNano())}}, nil
	})
	kc.PrependReactor("patch", "configmaps", func(a kt.Action) (bool, runtime.Object, error) {
		writes++
		var patch corev1.ConfigMap
		if err := json.Unmarshal(a.(kt.PatchAction).GetPatch(), &patch); err != nil || patch.ResourceVersion != "1" || patch.Data[budgetKey] == "" {
			t.Fatal("missing compare-and-swap precondition or reservation")
		}
		return true, nil, apierrors.NewConflict(corev1.Resource("configmaps"), budgetConfigMap, errors.New("another agent won"))
	})
	out, msg := applyMutation(context.Background(), d, m)
	if out != gateBlocked || !strings.Contains(msg, "1 used") || reads != 2 || writes != 1 {
		t.Fatalf("got %v %s reads=%d writes=%d", out, msg, reads, writes)
	}
}

func TestBudgetFailClosed(t *testing.T) {
	if NewPolicyBudget(nil, "agent") != nil || NewPolicyBudget(budgetClient(), "") != nil {
		t.Fatal("incomplete store enabled")
	}
	for _, tc := range []struct{ name, version, raw, why string }{
		{"missing", "", "", "cannot read"},
		{"unversioned", "", "{}", "resource version"},
		{"corrupt", "1", "{", "invalid policy"},
		{"null", "1", "null", "invalid policy"},
		{"negative", "1", `{"default/cap":[-1]}`, "invalid reservation"},
		{"timestamp", "1", `{"default/cap":[0]}`, "invalid reservation"},
		{"full", "1", `{"` + strings.Repeat("a", maxStoredBytes) + `":[` + fmt.Sprint(testNow.UnixNano()) + `]}`, "storage limit"},
		{"forbidden", "1", "{}", "cannot reserve"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kc := fake.NewSimpleClientset()
			if tc.name != "missing" {
				kc = fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "agent", Name: budgetConfigMap, ResourceVersion: tc.version}, Data: map[string]string{budgetKey: tc.raw}})
			}
			if tc.name == "forbidden" {
				kc.PrependReactor("patch", "configmaps", func(kt.Action) (bool, runtime.Object, error) {
					return true, nil, apierrors.NewForbidden(corev1.Resource("configmaps"), budgetConfigMap, errors.New("denied"))
				})
			}
			d, m := cappedAgent(t, kc)
			if out, msg := applyMutation(context.Background(), d, m); out != gateBlocked || !strings.Contains(msg, tc.why) {
				t.Fatalf("got %v %s", out, msg)
			}
		})
	}
}

func TestBudgetPreviewFailureAndExpiry(t *testing.T) {
	kc := budgetClient()
	d, m := cappedAgent(t, kc)
	pol := effectivePolicy(d, m.Namespace, m.Labels)
	if why := checkBudget(context.Background(), d, pol, false); why != "" || len(kc.Actions()) != 1 || kc.Actions()[0].GetVerb() != "get" {
		t.Fatalf("preview: %s", why)
	}
	m.Apply = func() error { return errors.New("unknown result") }
	if out, _ := applyMutation(context.Background(), d, m); out != gateFailed {
		t.Fatal("expected failed action")
	}
	d.Now = func() time.Time { return testNow.Add(time.Hour - time.Nanosecond) }
	if why := checkBudget(context.Background(), d, pol, false); !strings.Contains(why, "1 used") {
		t.Fatalf("lost failed attempt: %q", why)
	}
	other := *pol
	other.Namespace = "other"
	if why := checkBudget(context.Background(), d, &other, true); why != "" {
		t.Fatal(why)
	}
	d.Now = func() time.Time { return testNow.Add(time.Hour) }
	if why := checkBudget(context.Background(), d, pol, true); why != "" {
		t.Fatal(why)
	}
	if why := checkBudget(context.Background(), d, &other, false); !strings.Contains(why, "1 used") {
		t.Fatal("lost other namespace")
	}
}

func TestBudgetCancellationDuringReservation(t *testing.T) {
	kc := budgetClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	kc.PrependReactor("patch", "configmaps", func(kt.Action) (bool, runtime.Object, error) { cancel(); return false, nil, nil })
	d, m := cappedAgent(t, kc)
	if out, msg := applyMutation(ctx, d, m); out != gateBlocked || !strings.Contains(msg, "cancelled") {
		t.Fatalf("%v %s", out, msg)
	}
}

func TestBudgetRBAC(t *testing.T) {
	for _, role := range renderRoles(t) {
		if role.Metadata.Name != budgetConfigMap {
			continue
		}
		if role.Kind != "Role" || len(role.Rules) != 1 {
			t.Fatal("unexpected budget role")
		}
		rule := role.Rules[0]
		if strings.Join(rule.ResourceNames, ",") != budgetConfigMap || strings.Join(rule.Verbs, ",") != "get,patch" || strings.Join(rule.Resources, ",") != "configmaps" {
			t.Fatalf("unexpected budget access: %+v", rule)
		}
		return
	}
	t.Fatal("no budget role")
}

// Check the precise storage boundary and verify expired keys are removed on disk.
func TestBudgetStorageBoundary(t *testing.T) {
	kc := budgetClient()
	d, m := cappedAgent(t, kc)
	pol := effectivePolicy(d, m.Namespace, m.Labels)
	pol.MaxActionsPerHour = -1
	if why := checkBudget(context.Background(), d, pol, true); why != "" || len(kc.Actions()) != 0 {
		t.Fatal("uncapped policy accessed storage")
	}
	pol.MaxActionsPerHour = 1
	template := fmt.Sprintf(`{"default/cap":[%d]}`, testNow.UnixNano())
	pol.Name += strings.Repeat("x", maxStoredBytes-len(template))
	if why := checkBudget(context.Background(), d, pol, true); why != "" {
		t.Fatal(why)
	}
	d.Now = func() time.Time { return testNow.Add(time.Hour) }
	pol.Name = "fresh"
	if why := checkBudget(context.Background(), d, pol, true); why != "" {
		t.Fatal(why)
	}
	cm, err := kc.CoreV1().ConfigMaps("agent").Get(context.Background(), budgetConfigMap, metav1.GetOptions{})
	if err != nil || cm.Data[budgetKey] != fmt.Sprintf(`{"default/fresh":[%d]}`, d.clock().UnixNano()) {
		t.Fatal("expired key persisted")
	}
}

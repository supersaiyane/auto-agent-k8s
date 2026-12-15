package kube

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
	"github.com/supersaiyane/auto-agent-k8s/internal/ratelimit"
)

// ISS-004: every DaemonSet pod receives every node event. Only the agent on
// the node under pressure may act on it, so N agents produce one cordon.
func TestNodePressure_OnlyAgentOnThatNodeActs(t *testing.T) {
	ctx := context.Background()
	base, kc := newHandlerTestDeps(t)
	n := seedNode(t, ctx, kc, true, false)
	rec := &mutationRecorder{}
	rec.install(kc)

	for _, agentNode := range []string{"node-1", "node-2", "node-3", ""} {
		deps := *base
		fix := *base.Policy()
		fix.Mode = policy.Fix
		deps.Policies = policy.Static(&fix)
		openGuardrails(&deps)
		deps.NodeName = agentNode
		// Each agent is its own pod with its own in-memory dedup, as in a cluster.
		deps.Dedup = ratelimit.NewDeduplicator(time.Minute)
		handleNodePressure(ctx, &deps, n, n)
	}

	cordons := 0
	for _, a := range rec.all() {
		if strings.Contains(a, " nodes/") { // any write to a Node object
			cordons++
		}
	}
	if cordons != 1 {
		t.Fatalf("expected exactly one cordon from the agent on node-1, got %d (%v)", cordons, rec.all())
	}
}

// ISS-004: eviction listed pods in every namespace and ignored the allowlist.
func TestNodePressure_EvictsOnlyAllowlistedNamespaces(t *testing.T) {
	ctx := context.Background()
	deps, kc := newHandlerTestDeps(t)
	openGuardrails(deps)
	deps.NodeName = "node-1"
	n := seedNode(t, ctx, kc, true, false)
	seedPod(t, ctx, kc, "allowed", "node-1") // namespace default, allowlisted
	other := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "not-allowed", Namespace: "payments"},
		Spec:       corev1.PodSpec{NodeName: "node-1", Containers: []corev1.Container{{Name: "app", Image: "x"}}},
	}
	_, err := kc.CoreV1().Pods("payments").Create(ctx, other, metav1.CreateOptions{})
	mustCreate(t, err)
	rec := &mutationRecorder{}
	rec.install(kc)

	handleNodePressure(ctx, deps, n, n)

	var evictions []string
	for _, a := range rec.all() {
		if strings.HasSuffix(a, "/eviction") {
			evictions = append(evictions, a)
		}
	}
	if len(evictions) != 1 {
		t.Fatalf("expected one eviction (namespace default only), got %v", rec.all())
	}
}

func TestNodePressure_DisabledOrCordonFailed(t *testing.T) {
	for _, tc := range []struct {
		name              string
		enabled, pressure bool
	}{
		{"disabled", false, true}, {"disabled recovery", false, false}, {"failed patch", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			deps, kc := newHandlerTestDeps(t)
			openGuardrails(deps)
			deps.NodeName = "node-1"
			deps.NodeRemediation = tc.enabled
			n := seedNode(t, ctx, kc, tc.pressure, !tc.pressure)
			seedPod(t, ctx, kc, "api", "node-1")
			kc.PrependReactor("patch", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, errors.New("cordon refused")
			})
			kc.ClearActions()
			handleNodePressure(ctx, deps, n, n)
			if got := kc.Actions(); len(got) != 0 && !tc.enabled || tc.enabled && (len(got) != 1 || got[0].GetVerb() != "patch") {
				t.Fatalf("unexpected actions: %v", got)
			}
		})
	}
}

func TestRBAC_NodeRemediationOptIn(t *testing.T) {
	for _, scope := range []string{"agent.fixNamespaces={default}", "rbac.fixAnywhere=true"} {
		grants := grantsByAccount(t, "--set", scope, "--set", "agent.nodeRemediation=true")
		for _, p := range []perm{{"", "nodes", "patch"}, {"", "pods/eviction", "create"}} {
			if !grants["auto-agent-node"][p] || grants["auto-agent"][p] {
				t.Errorf("%s: expected only node agent to have %v", scope, p)
			}
		}
	}
}

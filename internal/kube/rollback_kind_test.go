//go:build kindsafety

package kube

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/supersaiyane/auto-agent-k8s/internal/config"
	"github.com/supersaiyane/auto-agent-k8s/internal/escalation"
	"github.com/supersaiyane/auto-agent-k8s/internal/httpx/httpxtest"
	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
	"github.com/supersaiyane/auto-agent-k8s/internal/ratelimit"
)

func TestSafetyRollback(t *testing.T) {
	d := stuckDeployment("api")
	prev := replicaSet("api-1", "api", "1")
	prev.Spec.Template.Labels = map[string]string{"build": "stable"}
	curr := replicaSet("api-2", "api", "2")
	reader := fake.NewSimpleClientset(d.DeepCopy(), prev.DeepCopy(), curr.DeepCopy())
	reader.PrependReactor("update", "deployments", refuse("deployments"))
	rollbackChecks(t, "default", reader, fake.NewSimpleClientset(d, prev, curr))
}

func TestKindRollback(t *testing.T) {
	cfg, admin := recoveryConfig(t)
	cfg.Impersonate.UserName = "rollback-reader"
	reader, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	const ns = "recovery-fixture"
	ds := reader.AppsV1().Deployments(ns)
	err = wait.PollUntilContextTimeout(t.Context(), time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		d, err := ds.Get(ctx, "api", meta.GetOptions{})
		return err == nil && d.Status.ObservedGeneration == d.Generation && isRolloutStuck(d), nil
	})
	if err != nil {
		t.Fatal("reader did not observe a stalled rollout", err)
	}
	rollbackChecks(t, ns, reader, admin)
}

func rollbackChecks(t *testing.T, ns string, reader, admin kubernetes.Interface) {
	ctx := t.Context()
	pages := httpxtest.New(func(w http.ResponseWriter, _ *http.Request) { httpxtest.JSON(w, 202, "{}") })
	defer pages.Close()
	harness := func(c kubernetes.Interface) *findingHarness {
		h := newFindingHarness(t)
		d := h.deps
		d.Client = c
		p := d.Policy()
		p.WatchNamespaces, p.FixNamespaces, p.FixCeiling = policy.NamespaceSet(ns), policy.NamespaceSet(ns), policy.NamespaceSet(ns)
		openGuardrails(d)
		d.Dedup.Stop()
		d.Dedup = ratelimit.NewDeduplicator(time.Second)
		t.Cleanup(d.Dedup.Stop)
		d.Breaker = ratelimit.NewCircuitBreaker(2, time.Minute)
		d.Escalation = escalation.NewChain(config.Escalation{PagerDutyRoutingKey: "fixture"}, pages.Client(time.Second))
		return h
	}
	denied := harness(reader)
	CheckStuckRollouts(ctx, denied.deps)
	denied.deps.Escalation.Wait()
	msgs := denied.slack.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "forbidden") {
		t.Fatalf("missing update denial: %v", msgs)
	}
	time.Sleep(1100 * time.Millisecond)
	CheckStuckRollouts(ctx, denied.deps)
	denied.deps.Escalation.Wait()
	msgs = denied.slack.Messages()
	reqs := pages.Requests()
	if len(msgs) != 2 || !strings.Contains(msgs[1], "circuit breaker") || len(reqs) != 1 || !strings.Contains(reqs[0].Body, "FixFailed "+ns+"/api") {
		t.Fatalf("retry or escalation: messages=%v pages=%d", msgs, len(reqs))
	}
	ds := admin.AppsV1().Deployments(ns)
	before, err := ds.Get(ctx, "api", meta.GetOptions{})
	if err != nil || before.Annotations["auto-agent.io/rollback-to"] != "" || !isRolloutStuck(before) {
		t.Fatalf("denied rollback changed target: %v", err)
	}
	restored := harness(admin)
	CheckStuckRollouts(ctx, restored.deps)
	restored.deps.Escalation.Wait()
	d, err := ds.Get(ctx, "api", meta.GetOptions{})
	if err != nil || d.Annotations["auto-agent.io/rollback-from"] != "2" || d.Annotations["auto-agent.io/rollback-to"] != "1" || d.Spec.Template.Labels["build"] != "stable" || len(pages.Requests()) != 1 {
		t.Fatalf("wrong rollback target: %v %v", err, restored.slack.Messages())
	}
	t.Log("Denied rollback escalated once to the local receiver. Breaker blocked the retry after dedup expiry. Authorized rollback restored revision 1.")
}

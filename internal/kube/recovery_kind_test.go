//go:build kindsafety

package kube

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	typed "k8s.io/client-go/kubernetes/typed/batch/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
	"github.com/supersaiyane/auto-agent-k8s/internal/events"
	"github.com/supersaiyane/auto-agent-k8s/internal/leader"
	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
	"github.com/supersaiyane/auto-agent-k8s/internal/ratelimit"
)

// Pause after the API commits the Job but before the caller sees the response.
type recoveryClient struct {
	kubernetes.Interface
	after    func() error
	writes   int
	failRead bool
	reads    int
}
type recoveryBatch struct {
	typed.BatchV1Interface
	c *recoveryClient
}
type recoveryJobs struct {
	typed.JobInterface
	c *recoveryClient
}

func (c *recoveryClient) BatchV1() typed.BatchV1Interface {
	return recoveryBatch{c.Interface.BatchV1(), c}
}

type recoveryCronJobs struct {
	typed.CronJobInterface
	c *recoveryClient
}

func (b recoveryBatch) CronJobs(ns string) typed.CronJobInterface {
	return recoveryCronJobs{b.BatchV1Interface.CronJobs(ns), b.c}
}
func (r recoveryCronJobs) Get(ctx context.Context, name string, opts meta.GetOptions) (*batch.CronJob, error) {
	r.c.reads++
	if r.c.failRead {
		return nil, context.DeadlineExceeded
	}
	return r.CronJobInterface.Get(ctx, name, opts)
}

func (b recoveryBatch) Jobs(ns string) typed.JobInterface {
	return recoveryJobs{b.BatchV1Interface.Jobs(ns), b.c}
}
func (j recoveryJobs) Create(ctx context.Context, job *batch.Job, opts meta.CreateOptions) (*batch.Job, error) {
	j.c.writes++
	got, err := j.JobInterface.Create(ctx, job, opts)
	if err == nil && j.c.after != nil {
		if err = j.c.after(); err != nil {
			return nil, err
		}
	}
	return got, err
}

func TestSafetyRecovery(t *testing.T) {
	c := fake.NewSimpleClientset()
	recoveryCases(t, c, c, true)
}

func recoveryConfig(t *testing.T) (*rest.Config, kubernetes.Interface) {
	path, cluster, uid := os.Getenv("KUBECONFIG"), os.Getenv("RECOVERY_CLUSTER"), os.Getenv("RECOVERY_UID")
	raw, err := clientcmd.LoadFromFile(path)
	if err != nil || cluster == "" || uid == "" || raw.CurrentContext != "kind-"+cluster {
		t.Fatal("use make e2e-recovery")
	}
	cfg, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Timeout = 10 * time.Second
	return cfg, recoveryAdmin(t, cfg, uid)
}
func recoveryAdmin(t *testing.T, cfg *rest.Config, uid string) kubernetes.Interface {
	c, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := c.CoreV1().Namespaces().Get(t.Context(), "recovery-fixture", meta.GetOptions{})
	if err != nil || string(ns.UID) != uid {
		t.Fatal("wrong fixture namespace")
	}
	return c
}
func TestKindRecovery(t *testing.T) {
	cfg, first := recoveryConfig(t)
	recoveryCases(t, first, recoveryAdmin(t, cfg, os.Getenv("RECOVERY_UID")), false)
}

func recoveryCases(t *testing.T, a, b kubernetes.Interface, offline bool) {
	for _, phase := range []string{"handoff", "before-dispatch", "lost-response"} {
		if !t.Run(phase, func(t *testing.T) { runRecovery(t, a, b, offline, phase) }) {
			return
		}
	}
	t.Run("breaker", func(t *testing.T) { recoveryBreaker(t, a, b, offline) })
}

func recoveryTerm(t *testing.T, ctx context.Context, c kubernetes.Interface, ns, id string) context.Context {
	e := leader.Start(ctx, c, ns, "repair", id)
	err := wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 30*time.Second, true, func(context.Context) (bool, error) { return e.IsLeader(), nil })
	if err != nil {
		t.Fatal(err)
	}
	lease, err := c.CoordinationV1().Leases(ns).Get(ctx, "repair", meta.GetOptions{})
	if err != nil || lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != id {
		t.Fatalf("expected lease holder %s: %v", id, err)
	}
	term := e.Term()
	if term == nil {
		t.Fatal("leadership ended early")
	}
	return term
}

func runRecovery(t *testing.T, a, b kubernetes.Interface, offline bool, phase string) {
	ctx := t.Context()
	ns := "repair-" + phase
	_, err := a.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}}, meta.CreateOptions{})
	mustCreate(t, err)
	for _, name := range []string{ApprovalsConfigMap, budgetConfigMap} {
		cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns}}
		if offline {
			cm.ResourceVersion = "1"
		}
		_, err = a.CoreV1().ConfigMaps(ns).Create(ctx, cm, meta.CreateOptions{})
		mustCreate(t, err)
	}
	cj := &batch.CronJob{ObjectMeta: meta.ObjectMeta{Name: "report", Namespace: ns}}
	if offline {
		cj.UID = "report"
		cj.ResourceVersion = "1"
	}
	cj.Spec.Schedule = "0 0 1 1 *"
	cj.Spec.JobTemplate.Spec.Suspend = new(true)
	cj.Spec.JobTemplate.Spec.Template = core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: map[string]string{"app": "api"}}, Spec: core.PodSpec{RestartPolicy: core.RestartPolicyNever, Containers: []core.Container{{Name: "report", Image: "busybox:1.36", Command: []string{"true"}}}}}
	cj, err = a.BatchV1().CronJobs(ns).Create(ctx, cj, meta.CreateOptions{})
	mustCreate(t, err)
	agentFor := func(c kubernetes.Interface) *Deps {
		d := newFindingHarness(t).deps
		d.Client = c
		t.Cleanup(d.Dedup.Stop)
		openGuardrails(d)
		p := d.Policy()
		p.WatchNamespaces, p.FixNamespaces, p.FixCeiling = policy.NamespaceSet(ns), policy.NamespaceSet(ns), policy.NamespaceSet(ns)
		d.Approvals = NewApprovals(30*time.Minute, []string{approver}).StoreIn(c, ns)
		d.PolicyBudget = NewPolicyBudget(c, ns)
		d.CRDStore.Update(ns, []crd.Policy{crdPolicy("cap", func(p *crd.Policy) { p.Namespace = ns; p.MaxActionsPerHour = 1 })})
		return d
	}
	first, second := &recoveryClient{Interface: a}, &recoveryClient{Interface: b}
	old, next := agentFor(first), agentFor(second)
	recorder := events.NewRecorder(50)
	old.Recorder = recorder
	m := proposeRunNow(old, cj, testNow)
	proposal, _, err := old.Approvals.propose(old, *m, "recovery", testNow)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		jobs, err := b.BatchV1().Jobs(ns).List(ctx, meta.ListOptions{})
		if err != nil || len(jobs.Items) != want || first.writes+second.writes != want {
			t.Fatalf("want %d Jobs, attempts %d, list %v", want, first.writes+second.writes, err)
		}
		if want == 1 && !meta.IsControlledBy(&jobs.Items[0], cj) {
			t.Fatal("wrong Job owner")
		}
		cm, err := b.CoreV1().ConfigMaps(ns).Get(ctx, budgetConfigMap, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var ledger map[string][]int64
		if raw := cm.Data[budgetKey]; raw != "" {
			if err = json.Unmarshal([]byte(raw), &ledger); err != nil {
				t.Fatal(err)
			}
		}
		if len(ledger[ns+"/cap"]) != want {
			t.Fatalf("want %d reservations, got %v", want, ledger)
		}
	}
	replay := func(term context.Context) {
		if _, err := ApproveFix(term, next, proposal.id, approver); !errors.Is(err, ErrApprovalDecided) {
			t.Fatalf("replay: %v", err)
		}
	}
	if phase != "handoff" {
		first.failRead = phase == "before-dispatch"
		first.after = func() error { return context.DeadlineExceeded }
		_, err = ApproveFix(ctx, old, proposal.id, approver)
		v := onlyApproval(t, next)
		if first.failRead {
			if !errors.Is(err, ErrApprovalStale) || v.Result != "blocked" || first.reads == 0 {
				t.Fatalf("unavailable target: %+v %v", v, err)
			}
			check(0)
		} else {
			if err != nil || v.Result != "failed" {
				t.Fatalf("lost response: %+v %v", v, err)
			}
			check(1)
		}
		replay(ctx)
		// A fresh proposal must re-read the target and respect the shared budget.
		live, err := b.BatchV1().CronJobs(ns).Get(ctx, cj.Name, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		fresh, _, err := next.Approvals.propose(next, *proposeRunNow(next, live, testNow.Add(time.Minute)), "retry", testNow)
		if err != nil {
			t.Fatal(err)
		}
		reads := second.reads
		msg, err := ApproveFix(ctx, next, fresh.id, approver)
		if err != nil || second.reads <= reads {
			t.Fatalf("retry without target validation: %s %v", msg, err)
		}
		if !first.failRead && !strings.Contains(msg, "actions per hour, 1 used") {
			t.Fatalf("retry missed reservation: %s", msg)
		}
		check(1)
		t.Logf("%s: initial result %s, replay refused, fresh request revalidated, one Job and one reservation", phase, v.Result)
		return
	}
	life, stop := context.WithCancel(ctx)
	defer stop()
	term := recoveryTerm(t, life, a, ns, "old")
	first.after = func() error {
		stop()
		successor := recoveryTerm(t, ctx, b, ns, "next")
		if term.Err() == nil {
			t.Fatal("old term still active")
		}
		if v := onlyApproval(t, next); v.State != approvalApproved || v.Result != "" || v.By != approver {
			t.Fatalf("claim: %+v", v)
		}
		replay(successor)
		check(1)
		return nil
	}
	msg, err := ApproveFix(term, old, proposal.id, approver)
	if err != nil {
		t.Fatalf("approval: %s %v", msg, err)
	}
	if v := onlyApproval(t, next); v.Result != "applied" || term.Err() == nil {
		t.Fatalf("handoff: %+v, %s", v, msg)
	}
	follow := *m
	follow.Apply = func() error { t.Fatal("old leader dispatched again"); return nil }
	if out, msg := applyMutation(term, old, follow); out != gateBlocked || !strings.Contains(msg, "cancelled") {
		t.Fatalf("late dispatch: %v %s", out, msg)
	}
	check(1)
	audits := 0
	for _, e := range recorder.Recent(50) {
		if e.Type == events.Audit && e.Action == "run_cronjob_now" && e.Result == "success" {
			audits++
		}
	}
	if audits != 1 {
		t.Fatalf("success audits: %d", audits)
	}
	t.Log("Lease transferred with result pending, replay refused, one Job, one reservation and one successful audit")
}

// TEST-06 uses an existing ConfigMap to force two API conflicts. Remove the
// conflict while the breaker is open so an early retry would actually succeed.
func recoveryBreaker(t *testing.T, a, b kubernetes.Interface, offline bool) {
	ctx := t.Context()
	const ns = "repair-breaker"
	_, err := a.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}}, meta.CreateOptions{})
	mustCreate(t, err)
	maps := a.CoreV1().ConfigMaps(ns)
	witness := b.CoreV1().ConfigMaps(ns)
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "probe", Namespace: ns}}
	_, err = maps.Create(ctx, cm, meta.CreateOptions{})
	mustCreate(t, err)
	d := newFindingHarness(t).deps
	t.Cleanup(d.Dedup.Stop)
	d.Client = a
	openGuardrails(d)
	p := d.Policy()
	p.WatchNamespaces, p.FixNamespaces, p.FixCeiling = policy.NamespaceSet(ns), policy.NamespaceSet(ns), policy.NamespaceSet(ns)
	window := 5 * time.Second
	if offline {
		window = 500 * time.Millisecond
	}
	d.Breaker = ratelimit.NewCircuitBreaker(3, window)
	attempts := 0
	m := mutation{Namespace: ns, Workload: "deployment/probe", Reason: "RolloutStuck", ActionType: "rollback", Apply: func() error {
		attempts++
		probe := cm.DeepCopy()
		probe.Data = map[string]string{"result": "recovered"}
		_, err := maps.Create(ctx, probe, meta.CreateOptions{})
		if attempts <= 2 && !apierrors.IsAlreadyExists(err) {
			t.Fatalf("expected collision: %v", err)
		}
		return err
	}}
	check := func(want gateOutcome, count int) {
		t.Helper()
		out, msg := applyMutation(ctx, d, m)
		if out != want || attempts != count || (want == gateBlocked && !strings.Contains(msg, "circuit breaker")) {
			t.Fatalf("outcome %v, attempts %d: %s", out, attempts, msg)
		}
	}
	check(gateFailed, 1)
	check(gateFailed, 2)
	check(gateBlocked, 2)
	mustCreate(t, maps.Delete(ctx, cm.Name, meta.DeleteOptions{}))
	check(gateBlocked, 2)
	if _, err := witness.Get(ctx, cm.Name, meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("unexpected early recovery: %v", err)
	}
	err = wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 2*window, true, func(context.Context) (bool, error) { return !d.Breaker.IsTripped(ns, m.Workload), nil })
	if err != nil {
		t.Fatal(err)
	}
	check(gateApplied, 3)
	got, err := witness.Get(ctx, cm.Name, meta.GetOptions{})
	if err != nil || got.Data["result"] != "recovered" {
		t.Fatalf("missing probe after recovery: %v", err)
	}
	t.Log("Two API conflicts, two blocked attempts and one successful write after reset")
}

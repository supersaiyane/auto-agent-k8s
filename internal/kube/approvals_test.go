package kube

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/supersaiyane/auto-agent-k8s/internal/alertmanager"
	"github.com/supersaiyane/auto-agent-k8s/internal/config"
	"github.com/supersaiyane/auto-agent-k8s/internal/escalation"
	eventsvc "github.com/supersaiyane/auto-agent-k8s/internal/events"
	"github.com/supersaiyane/auto-agent-k8s/internal/httpx/httpxtest"
	"github.com/supersaiyane/auto-agent-k8s/internal/obs"
	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
	"github.com/supersaiyane/auto-agent-k8s/internal/ratelimit"
)

const approver = "slack:U123ABC"

// blockSlack records Block Kit posts besides text.
type blockSlack struct {
	mockSlackClient
	bmu    sync.Mutex
	blocks [][]map[string]interface{}
}

func (b *blockSlack) PostBlocks(bl []map[string]interface{}) error {
	b.bmu.Lock()
	defer b.bmu.Unlock()
	b.blocks = append(b.blocks, bl)
	return nil
}

func testHPA() *autoscalingv2.HorizontalPodAutoscaler {
	return &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", UID: "hpa", ResourceVersion: "1"},
		Status: autoscalingv2.HorizontalPodAutoscalerStatus{Conditions: []autoscalingv2.HorizontalPodAutoscalerCondition{{Type: autoscalingv2.ScalingLimited, Status: corev1.ConditionTrue, Reason: "TooManyReplicas"}}},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{MaxReplicas: 4,
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{Kind: "Deployment", Name: "web"}}}
}

// approvalHarness is a finding harness with the queue on and a clock the
// test moves.
func approvalHarness(t *testing.T, approvers []string, objs ...runtime.Object) (*findingHarness, *blockSlack, *time.Time) {
	t.Helper()
	for _, obj := range objs {
		if _, ok := obj.(*autoscalingv2.HorizontalPodAutoscaler); ok {
			objs = append(objs, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", UID: "web", ResourceVersion: "1"}})
			break
		}
	}
	h := newFindingHarness(t, objs...)
	bs := &blockSlack{}
	now := testNow
	h.deps.Slack = bs
	h.deps.Now = func() time.Time { return now }
	h.deps.Approvals = NewApprovals(30*time.Minute, approvers)
	h.deps.Limiter = ratelimit.NewActionLimiter(10, 10*time.Minute)
	return h, bs, &now
}

func hpaFinding(deps *Deps) finding {
	return finding{Reason: "HPAMaxedOut", Namespace: "default", Workload: "deployment/web", Severity: eventsvc.SevWarning,
		Rung: RungGuided, Target: RungApprove, Subject: "web", Summary: "held at max",
		Proposal: proposeHPAMax(deps, testHPA(), "deployment/web", 6)}
}

func maxReplicas(t *testing.T, h *findingHarness) int32 {
	t.Helper()
	got, err := h.deps.Client.AutoscalingV2().HorizontalPodAutoscalers("default").Get(context.Background(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return got.Spec.MaxReplicas
}

func onlyApproval(t *testing.T, deps *Deps) ApprovalView {
	t.Helper()
	l := ListApprovals(deps)
	if len(l) != 1 {
		t.Fatalf("want one approval, got %+v", l)
	}
	return l[0]
}

func auditHas(h *findingHarness, result, detail string) bool {
	for _, e := range h.rec.Recent(100) {
		if e.Type == eventsvc.Audit && e.Result == result && strings.Contains(e.Message, detail) {
			return true
		}
	}
	return false
}

func TestApprovals_ApproveAppliesOnceAndRecordsApprover(t *testing.T) {
	h, bs, _ := approvalHarness(t, []string{approver}, testHPA())
	report(context.Background(), h.deps, hpaFinding(h.deps))

	item := onlyApproval(t, h.deps)
	msgs := bs.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "approval `"+item.ID+"`") {
		t.Fatalf("finding message should name the approval: %q", msgs)
	}
	if len(bs.blocks) != 1 || !strings.Contains(fmt.Sprint(bs.blocks[0]), item.ID) {
		t.Fatalf("want one Approve/Reject block naming %s, got %v", item.ID, bs.blocks)
	}
	if maxReplicas(t, h) != 4 {
		t.Fatal("nothing may change before approval")
	}

	if _, err := ApproveFix(context.Background(), h.deps, item.ID, "slack:UNOBODY"); !errors.Is(err, ErrNotApprover) {
		t.Fatalf("an unlisted user must be refused, got %v", err)
	}
	if maxReplicas(t, h) != 4 {
		t.Fatal("a refused approval changed the cluster")
	}

	msg, err := ApproveFix(context.Background(), h.deps, item.ID, approver)
	if err != nil || !strings.Contains(msg, "raised maxReplicas") {
		t.Fatalf("approve: %q %v", msg, err)
	}
	if got := maxReplicas(t, h); got != 6 {
		t.Fatalf("maxReplicas = %d, want 6", got)
	}
	if v := onlyApproval(t, h.deps); v.State != approvalApproved || v.By != approver || v.Result != "applied" {
		t.Fatalf("view after approve: %+v", v)
	}
	if !auditHas(h, "success", "approved by "+approver) {
		t.Fatal("the audit must record who approved")
	}

	if _, err := ApproveFix(context.Background(), h.deps, item.ID, approver); !errors.Is(err, ErrApprovalDecided) {
		t.Fatalf("a replayed approval must be refused, got %v", err)
	}
}

func TestApprovals_ExpiredAndRejectedAreRefused(t *testing.T) {
	h, _, now := approvalHarness(t, []string{approver}, testHPA())
	report(context.Background(), h.deps, hpaFinding(h.deps))
	id := onlyApproval(t, h.deps).ID
	*now = now.Add(31 * time.Minute)
	if _, err := ApproveFix(context.Background(), h.deps, id, approver); !errors.Is(err, ErrApprovalDecided) {
		t.Fatalf("an expired approval must be refused, got %v", err)
	}
	if v := onlyApproval(t, h.deps); v.State != approvalExpired {
		t.Fatalf("state = %s, want expired", v.State)
	}

	h2, _, _ := approvalHarness(t, []string{approver}, testHPA())
	report(context.Background(), h2.deps, hpaFinding(h2.deps))
	id = onlyApproval(t, h2.deps).ID
	if err := RejectFix(h2.deps, id, "dashboard"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveFix(context.Background(), h2.deps, id, approver); !errors.Is(err, ErrApprovalDecided) {
		t.Fatalf("a rejected approval must not apply, got %v", err)
	}
	if maxReplicas(t, h2) != 4 || !auditHas(h2, "rejected", "rejected by dashboard") {
		t.Fatal("reject must change nothing and be audited")
	}
	if err := RejectFix(h2.deps, "nope", "dashboard"); !errors.Is(err, ErrApprovalUnknown) {
		t.Fatalf("unknown id: %v", err)
	}
	if _, err := ApproveFix(context.Background(), h2.deps, "nope", approver); !errors.Is(err, ErrApprovalUnknown) {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestApprovals_GuardrailsCheckedAgainAtApproval(t *testing.T) {
	h, _, _ := approvalHarness(t, []string{approver}, testHPA())
	report(context.Background(), h.deps, hpaFinding(h.deps))
	id := onlyApproval(t, h.deps).ID
	h.deps.Limiter = nil // the rate limiter fails closed
	msg, err := ApproveFix(context.Background(), h.deps, id, approver)
	if err != nil || !strings.Contains(msg, "rate limited") {
		t.Fatalf("approve under a closed limiter: %q %v", msg, err)
	}
	if maxReplicas(t, h) != 4 || onlyApproval(t, h.deps).Result != "blocked" {
		t.Fatal("the gate must still block an approved change")
	}
}

func TestApprovals_OffOrOutOfScopeQueuesNothing(t *testing.T) {
	cases := []struct {
		name      string
		approvers []string
		mode      policy.Mode
		want      string
	}{
		{"no approvers", nil, policy.Fix, "no approvers are set"},
		{"dry-run", []string{approver}, policy.DryRun, "needs fix mode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, bs, _ := approvalHarness(t, c.approvers, testHPA())
			pol := testPolicy()
			pol.Mode = c.mode
			h.deps.Policies = policy.Static(pol)
			report(context.Background(), h.deps, hpaFinding(h.deps))
			if l := ListApprovals(h.deps); len(l) != 0 {
				t.Fatalf("queued %+v", l)
			}
			if msgs := bs.Messages(); len(msgs) != 1 || !strings.Contains(msgs[0], c.want) {
				t.Fatalf("message %q should say %q", msgs, c.want)
			}
			if _, err := ApproveFix(context.Background(), h.deps, "x", approver); err == nil {
				t.Fatal("nothing to approve")
			}
		})
	}
}

func TestApprovals_SameChangeQueuedOnce(t *testing.T) {
	h, bs, _ := approvalHarness(t, []string{approver}, testHPA())
	f := hpaFinding(h.deps)
	report(context.Background(), h.deps, f)
	h.deps.Dedup.Reset(dedupKey(f.Namespace, f.Workload+"/"+f.Subject, f.Reason))
	report(context.Background(), h.deps, f)
	if l := ListApprovals(h.deps); len(l) != 1 || len(bs.blocks) != 1 || len(bs.Messages()) != 2 {
		t.Fatalf("one change, one approval and one button set: %d items, %d posts, %d messages", len(l), len(bs.blocks), len(bs.Messages()))
	}
}

func TestApprovals_QueueBounded(t *testing.T) {
	a := NewApprovals(time.Minute, []string{approver})
	for i := 0; i < maxApprovals; i++ {
		if _, _, err := a.propose(nil, mutation{ActionType: "x", Namespace: "default", Workload: fmt.Sprintf("w%d", i)}, "", testNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := a.propose(nil, mutation{ActionType: "y"}, "", testNow); !errors.Is(err, errApprovalQueueFull) {
		t.Fatalf("a full queue of pending items must refuse more, got %v", err)
	}
	if _, _, err := a.propose(nil, mutation{ActionType: "y"}, "", testNow.Add(2*time.Minute)); err != nil {
		t.Fatalf("expired items must make room: %v", err)
	}
}

func TestApprovalFixes_Changes(t *testing.T) {
	cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: "nightly", Namespace: "default", UID: "u1"},
		Spec: batchv1.CronJobSpec{JobTemplate: batchv1.JobTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "n"}},
			Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "busybox"}}}}}}}}
	paused := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"}, Spec: appsv1.DeploymentSpec{Paused: true}}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "default"}}
	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "default"}}
	stuck := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "agent-x", Namespace: "default"}}
	h := newFindingHarness(t, cj, paused, pvc, ds, stuck)
	ctx := context.Background()

	for _, m := range []*mutation{proposeRunNow(h.deps, cj, testNow), proposeResume(h.deps, paused),
		proposeExpandPVC(h.deps, pvc, 12), proposeDeleteStuck(h.deps, ds, []string{"agent-x"}, nil)} {
		if err := m.Apply(); err != nil {
			t.Fatalf("%s: %v", m.ActionType, err)
		}
	}
	jobs, err := h.deps.Client.BatchV1().Jobs("default").List(ctx, metav1.ListOptions{})
	if err != nil || len(jobs.Items) != 1 {
		t.Fatalf("want one job: %v %v", jobs, err)
	}
	j := jobs.Items[0]
	if j.Name != manualJobName("nightly", testNow) || j.Annotations["cronjob.kubernetes.io/instantiate"] != "manual" ||
		len(j.OwnerReferences) != 1 || j.OwnerReferences[0].Kind != "CronJob" || j.Labels["app"] != "n" {
		t.Fatalf("job not built from the cronjob: %+v", j.ObjectMeta)
	}
	if d, err := h.deps.Client.AppsV1().Deployments("default").Get(ctx, "web", metav1.GetOptions{}); err != nil || d.Spec.Paused {
		t.Fatalf("deployment still paused: %v", err)
	}
	c, err := h.deps.Client.CoreV1().PersistentVolumeClaims("default").Get(ctx, "data", metav1.GetOptions{})
	if err != nil || c.Spec.Resources.Requests.Storage().String() != "12Gi" {
		t.Fatalf("claim: %v %v", c.Spec.Resources.Requests, err)
	}
	if _, err := h.deps.Client.CoreV1().Pods("default").Get(ctx, "agent-x", metav1.GetOptions{}); err == nil {
		t.Fatal("stuck pod not deleted")
	}
	if err := proposeDeleteStuck(h.deps, ds, []string{"gone"}, nil).Apply(); err == nil {
		t.Fatal("a failed delete must be returned")
	}
}

func TestManualJobNameFitsALabel(t *testing.T) {
	for _, name := range []string{"short", strings.Repeat("a", 80), strings.Repeat("b", 44) + "-x"} {
		n := manualJobName(name, testNow)
		if len(n) > 63 || !strings.HasSuffix(n, fmt.Sprintf("-manual-%d", testNow.Unix())) || strings.Contains(n, "--") {
			t.Errorf("manualJobName(%q) = %q (%d)", name, n, len(n))
		}
	}
}

func TestTemplateOwnerAndCPUPatch(t *testing.T) {
	yes := true
	ctrl := func(kind, name string) []metav1.OwnerReference {
		return []metav1.OwnerReference{{Kind: kind, Name: name, Controller: &yes}}
	}
	cases := []struct {
		pod      *corev1.Pod
		kind, nm string
		ok       bool
	}{
		{&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"pod-template-hash": "abc"}, OwnerReferences: ctrl("ReplicaSet", "web-abc")}}, "Deployment", "web", true},
		{&corev1.Pod{ObjectMeta: metav1.ObjectMeta{OwnerReferences: ctrl("StatefulSet", "db")}}, "StatefulSet", "db", true},
		{&corev1.Pod{ObjectMeta: metav1.ObjectMeta{OwnerReferences: ctrl("DaemonSet", "agent")}}, "DaemonSet", "agent", true},
		{&corev1.Pod{ObjectMeta: metav1.ObjectMeta{OwnerReferences: ctrl("ReplicaSet", "bare")}}, "", "", false},
		{&corev1.Pod{ObjectMeta: metav1.ObjectMeta{OwnerReferences: ctrl("Job", "j")}}, "", "", false},
	}
	for _, c := range cases {
		k, n, ok := templateOwner(c.pod)
		if k != c.kind || n != c.nm || ok != c.ok {
			t.Errorf("templateOwner(%v) = %s %s %v", c.pod.OwnerReferences, k, n, ok)
		}
	}

	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{
			{Name: "app", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}}},
			{Name: "side", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")}}}}}}}}
	h := newFindingHarness(t, dep)
	pod := cases[0].pod
	pod.Namespace = "default"
	m, err := proposeCPULimit(h.deps, pod, "app", resource.NewMilliQuantity(650, resource.DecimalSI))
	if err != nil || m == nil || m.Workload != "deployment/web" {
		t.Fatalf("proposal: %+v %v", m, err)
	}
	if err := m.Apply(); err != nil {
		t.Fatal(err)
	}
	got, err := h.deps.Client.AppsV1().Deployments("default").Get(context.Background(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cs := got.Spec.Template.Spec.Containers
	if len(cs) != 2 || cs[0].Resources.Limits.Cpu().String() != "650m" || cs[1].Resources.Limits.Cpu().String() != "100m" {
		t.Fatalf("containers after patch: %+v", cs)
	}
	if m, err := proposeCPULimit(h.deps, cases[4].pod, "app", resource.NewMilliQuantity(650, resource.DecimalSI)); m != nil || err != nil {
		t.Fatal("a Job pod has no template to patch")
	}
}

// ISS-080: a critical finding and a failed fix page the escalation chain,
// once each per dedup window; warnings do not.
func TestEscalation_CriticalFindingsAndFailedFixes(t *testing.T) {
	s := httpxtest.New(func(w http.ResponseWriter, _ *http.Request) { httpxtest.JSON(w, 202, `{}`) })
	defer s.Close()
	h, _, _ := approvalHarness(t, nil)
	h.deps.Escalation = escalation.NewChain(config.Escalation{PagerDutyRoutingKey: "rk"}, s.Client(time.Second))
	ctx := context.Background()

	report(ctx, h.deps, finding{Reason: "Warned", Namespace: "default", Workload: "deployment/a", Severity: eventsvc.SevWarning, Rung: RungGuided, Summary: "w"})
	crit := finding{Reason: "NodeDown", Namespace: "default", Workload: "deployment/b", Severity: eventsvc.SevCritical, Rung: RungAlert, Summary: "down"}
	report(ctx, h.deps, crit)
	report(ctx, h.deps, crit) // a repeat inside the dedup window
	fail := mutation{Namespace: "default", Workload: "deployment/c", Reason: "CrashLoopBackOff", ActionType: "delete_pod",
		Apply: func() error { return errors.New("forbidden") }}
	for i := 0; i < 2; i++ {
		if out, _ := applyMutation(ctx, h.deps, fail); out != gateFailed {
			t.Fatalf("outcome %v, want failed", out)
		}
	}
	h.deps.Escalation.Wait()
	reqs := s.Requests()
	if len(reqs) != 2 || !strings.Contains(reqs[0].Body+reqs[1].Body, "NodeDown default/deployment/b") ||
		!strings.Contains(reqs[0].Body+reqs[1].Body, "FixFailed default/deployment/c") {
		t.Fatalf("want one page for the critical finding and one for the failed fix, got %d: %+v", len(reqs), reqs)
	}
}

// ISS-018: a finding and a gate decision each leave a span with names only.
func TestTracing_FindingAndGateSpans(t *testing.T) {
	before := otel.GetTracerProvider()
	defer otel.SetTracerProvider(before)
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	otel.SetTracerProvider(tp)

	h, _, _ := approvalHarness(t, nil, testHPA())
	report(context.Background(), h.deps, finding{Reason: "NodeDown", Namespace: "default", Workload: "deployment/b",
		Severity: eventsvc.SevCritical, Rung: RungAlert, Summary: "secret=hunter2 in the summary"})
	applyMutation(context.Background(), h.deps, mutation{Namespace: "default", Workload: "deployment/c", Reason: "r",
		ActionType: "delete_pod", Apply: func() error { return nil }})
	spans := exp.GetSpans()
	names := map[string]map[string]string{}
	for _, s := range spans {
		attrs := map[string]string{}
		for _, a := range s.Attributes {
			attrs[string(a.Key)] = a.Value.String()
			if strings.Contains(a.Value.String(), "hunter2") {
				t.Fatalf("span %s carries message text", s.Name)
			}
		}
		names[s.Name] = attrs
	}
	if names["finding NodeDown"]["workload"] != "deployment/b" || names["finding NodeDown"]["rung"] != "R0" {
		t.Fatalf("finding span: %+v", names)
	}
	if names["gate delete_pod"]["outcome"] != "applied" {
		t.Fatalf("gate span: %+v", names)
	}
}

// D8: only a pending item for the very same change absorbs a proposal; a
// decided one, or one for another namespace, does not.
func TestApprovals_ProposeMatchesOnlyAPendingSameChange(t *testing.T) {
	a := NewApprovals(time.Hour, []string{approver})
	m := mutation{ActionType: "raise_hpa_max", Namespace: "default", Workload: "deployment/web", SuggestMsg: "raise to 6"}
	first, isNew, err := a.propose(nil, m, "", testNow)
	if err != nil || !isNew {
		t.Fatal(err)
	}
	other := m
	other.Namespace = "payments"
	if p, isNew, _ := a.propose(nil, other, "", testNow); !isNew || p.id == first.id {
		t.Fatal("the same action in another namespace is a new approval")
	}
	first.state = approvalRejected
	if p, isNew, _ := a.propose(nil, m, "", testNow); !isNew || p.id == first.id {
		t.Fatal("a decided item never absorbs a new proposal")
	}
}

// D8: proposable is fix mode and inside the fix scope; cluster-scoped
// changes have no namespace and are proposable in fix mode.
func TestProposable(t *testing.T) {
	pol := testPolicy() // fix mode, fix scope "default"
	cases := []struct {
		ns   string
		want bool
	}{{"default", true}, {"payments", false}, {"", true}}
	for _, c := range cases {
		if got := proposable(pol, mutation{Namespace: c.ns}); got != c.want {
			t.Errorf("namespace %q: %v, want %v", c.ns, got, c.want)
		}
	}
	dry := testPolicy()
	dry.Mode = policy.DryRun
	if proposable(dry, mutation{Namespace: "default"}) {
		t.Fatal("dry-run never proposes")
	}
}

type failingBlocks struct{ mockSlackClient }

func (*failingBlocks) PostBlocks([]map[string]interface{}) error { return errors.New("webhook gone") }

// D8: a failed Approve/Reject post is counted, not only logged.
func TestApprovalButtons_FailureCounted(t *testing.T) {
	h := newFindingHarness(t)
	h.deps.Slack = &failingBlocks{}
	before := testutil.ToFloat64(obs.HandlerErrorsTotal.WithLabelValues("approvals", "slack"))
	postApprovalButtons(h.deps, &pendingApproval{id: "x", m: mutation{SuggestMsg: "s"}})
	if got := testutil.ToFloat64(obs.HandlerErrorsTotal.WithLabelValues("approvals", "slack")) - before; got != 1 {
		t.Fatalf("counted %v", got)
	}
	h.deps.Slack = &blockSlack{}
	postApprovalButtons(h.deps, &pendingApproval{id: "y", m: mutation{SuggestMsg: "s"}})
	if got := testutil.ToFloat64(obs.HandlerErrorsTotal.WithLabelValues("approvals", "slack")) - before; got != 1 {
		t.Fatalf("a good post is not counted as a failure: %v", got)
	}
}

// D8: the approver joins any detail, and stands alone without one.
func TestApprovalNote(t *testing.T) {
	cases := []struct{ by, detail, want string }{
		{"", "rate limited", "rate limited"},
		{"slack:U1", "", "approved by slack:U1"},
		{"slack:U1", "rate limited", "rate limited; approved by slack:U1"},
	}
	for _, c := range cases {
		if got := approvalNote(mutation{ApprovedBy: c.by}, c.detail); got != c.want {
			t.Errorf("approvalNote(%q, %q) = %q, want %q", c.by, c.detail, got, c.want)
		}
	}
}

// D8: without a dedup store a refused fix does not page, and does not panic.
func TestEscalateFailedFix_NeedsDedup(t *testing.T) {
	s := httpxtest.New(func(w http.ResponseWriter, _ *http.Request) { httpxtest.JSON(w, 202, `{}`) })
	defer s.Close()
	h := newFindingHarness(t)
	h.deps.Escalation = escalation.NewChain(config.Escalation{PagerDutyRoutingKey: "rk"}, s.Client(time.Second))
	h.deps.Dedup = nil
	escalateFailedFix(h.deps, mutation{Namespace: "default", Workload: "deployment/a", ActionType: "delete_pod"}, errors.New("x"))
	h.deps.Escalation.Wait()
	if n := len(s.Requests()); n != 0 {
		t.Fatalf("paged %d times without a dedup store", n)
	}
}

// D8: who may approve from Slack.
func TestApprovals_IsApprover(t *testing.T) {
	a := NewApprovals(time.Hour, []string{approver, ""})
	if !a.IsApprover(approver) || a.IsApprover("slack:UOTHER") || a.IsApprover("") {
		t.Fatal("only listed, non-empty identities approve")
	}
	var off *Approvals
	if off.IsApprover(approver) || NewApprovals(time.Hour, nil).IsApprover(approver) {
		t.Fatal("a queue that is off has no approvers")
	}
}

// D8: a full queue is reported in the finding's message, not silently.
func TestQueueApproval_FullQueueIsReported(t *testing.T) {
	h, bs, _ := approvalHarness(t, []string{approver}, testHPA())
	for i := 0; i < maxApprovals; i++ {
		if _, _, err := h.deps.Approvals.propose(nil, mutation{ActionType: "x", Namespace: "default", Workload: fmt.Sprintf("w%d", i)}, "", testNow); err != nil {
			t.Fatal(err)
		}
	}
	report(context.Background(), h.deps, hpaFinding(h.deps))
	if msgs := bs.Messages(); len(msgs) != 1 || !strings.Contains(msgs[0], "could not queue this change: approval queue is full") {
		t.Fatalf("message: %q", msgs)
	}
}

// D8: a tripped circuit breaker blocks the action and tells Alertmanager.
func TestGuardrails_TrippedBreakerAlerts(t *testing.T) {
	s := httpxtest.New(func(w http.ResponseWriter, _ *http.Request) { httpxtest.JSON(w, 200, `{}`) })
	defer s.Close()
	h := newFindingHarness(t)
	h.deps.Limiter = ratelimit.NewActionLimiter(10, time.Minute)
	h.deps.Breaker = ratelimit.NewCircuitBreaker(1, time.Hour) // the first action trips it
	h.deps.AlertManager = alertmanager.New("http://alertmanager.test", s.Client(time.Second))
	m := mutation{Namespace: "default", Workload: "deployment/a", Reason: "r", ActionType: "delete_pod", Apply: func() error { return nil }}
	out, msg := applyMutation(context.Background(), h.deps, m)
	if out != gateBlocked || !strings.Contains(msg, "circuit breaker tripped") {
		t.Fatalf("outcome %v %q", out, msg)
	}
	if len(s.Requests()) == 0 {
		t.Fatal("Alertmanager was not told the breaker tripped")
	}
	h.deps.AlertManager = nil
	if out, _ := applyMutation(context.Background(), h.deps, m); out != gateBlocked {
		t.Fatal("without Alertmanager the breaker still blocks")
	}
}

// TEST-06: the breaker counts dispatch attempts even when the API refuses
// them. Virtual time lets us check the exact recovery boundary.
func TestGateFailureRecoveryWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFindingHarness(t)
		defer h.deps.Dedup.Stop()
		openGuardrails(h.deps)
		h.deps.Breaker = ratelimit.NewCircuitBreaker(3, time.Hour)
		calls := 0
		m := mutation{Namespace: "default", Workload: "deployment/api", Reason: "RolloutStuck", ActionType: "rollback", Apply: func() error {
			calls++
			if calls <= 2 {
				return errors.New("test API refused rollback")
			}
			return nil
		}}
		check := func(want gateOutcome, count int) {
			t.Helper()
			out, msg := applyMutation(context.Background(), h.deps, m)
			if out != want || calls != count || (want == gateBlocked && !strings.Contains(msg, "circuit breaker")) {
				t.Fatalf("out=%v calls=%d msg=%s", out, calls, msg)
			}
		}
		check(gateFailed, 1)
		check(gateFailed, 2)
		check(gateBlocked, 2)
		time.Sleep(time.Hour - time.Nanosecond)
		check(gateBlocked, 2)
		time.Sleep(time.Nanosecond)
		check(gateApplied, 3)
	})
}

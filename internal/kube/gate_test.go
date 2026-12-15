package kube

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/supersaiyane/auto-agent-k8s/internal/config"
	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
	"github.com/supersaiyane/auto-agent-k8s/internal/ratelimit"
)

// mutationRecorder records every write verb the fake API server receives.
type mutationRecorder struct {
	mu      sync.Mutex
	actions []string
}

func (r *mutationRecorder) install(kc *fake.Clientset) {
	kc.PrependReactor("*", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		switch a.GetVerb() {
		case "create", "update", "patch", "delete", "delete-collection":
			r.mu.Lock()
			r.actions = append(r.actions, a.GetVerb()+" "+a.GetResource().Resource+"/"+a.GetSubresource())
			r.mu.Unlock()
		}
		return false, nil, nil
	})
}

func (r *mutationRecorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.actions...)
}

// openGuardrails gives the deps guardrails that allow every action.
func openGuardrails(deps *Deps) {
	deps.QuietHours = NewQuietHours("")
	deps.BlastRadius = NewBlastRadiusTracker(100, time.Hour)
	deps.Breaker = ratelimit.NewCircuitBreaker(100, time.Hour)
	deps.Limiter = ratelimit.NewActionLimiter(100, time.Hour)
	deps.HousekeepingLimiter = ratelimit.NewActionLimiter(100, time.Hour)
	deps.DryRunLog = NewDryRunLog(50)
}

// mutatingDriver seeds the fake cluster for one remediation path and returns
// the call that, in fix mode with open guardrails, changes the cluster.
type mutatingDriver struct {
	name  string
	setup func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func()
}

func mustCreate(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
}

var isController = true

func seedPod(t *testing.T, ctx context.Context, kc *fake.Clientset, name, node string) *corev1.Pod {
	t.Helper()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default",
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "api-rs", Controller: &isController}}},
		Spec: corev1.PodSpec{NodeName: node, Containers: []corev1.Container{{Name: "app", Image: "api:v1"}}},
	}
	_, err := kc.CoreV1().Pods("default").Create(ctx, pod, metav1.CreateOptions{})
	mustCreate(t, err)
	return pod
}

func seedDeployment(t *testing.T, ctx context.Context, kc *fake.Clientset, replicas int32) *appsv1.Deployment {
	t.Helper()
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "default"},
		Spec: appsv1.DeploymentSpec{Replicas: &replicas,
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "api"}}}},
	}
	_, err := kc.AppsV1().Deployments("default").Create(ctx, d, metav1.CreateOptions{})
	mustCreate(t, err)
	return d
}

func seedNode(t *testing.T, ctx context.Context, kc *fake.Clientset, pressure, cordonedByUs bool) *corev1.Node {
	t.Helper()
	status := corev1.ConditionFalse
	if pressure {
		status = corev1.ConditionTrue
	}
	n := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
		Status:     corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeMemoryPressure, Status: status}}},
	}
	if cordonedByUs {
		n.Spec.Unschedulable = true
		n.Annotations = map[string]string{"auto-agent.io/cordoned": "true"}
	}
	_, err := kc.CoreV1().Nodes().Create(ctx, n, metav1.CreateOptions{})
	mustCreate(t, err)
	return n
}

// mutatingDrivers lists every remediation path that sends a write to the API
// server. TestMutationsOnlyThroughGate proves no write exists outside the
// gate; this table proves the gate holds for each path that reaches it.
var mutatingDrivers = []mutatingDriver{
	{"config reload", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		d := deployUsing("api", envSpec("app", "level"), nil)
		_, err := kc.AppsV1().Deployments("default").Create(ctx, d, metav1.CreateOptions{})
		mustCreate(t, err)
		r := NewReloader(deps, config.Reload{Enabled: true, On: "auto"}, func() bool { return true })
		return func() {
			r.configMapChanged(cmap(map[string]string{"level": "1"}), cmap(map[string]string{"level": "2"}))
			r.reloadTick(ctx)
		}
	}},
	{"crashloop delete pod", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		pod := seedPod(t, ctx, kc, "api-1", "node-1")
		return func() { handleCrashLoop(ctx, deps, pod, "app") }
	}},
	{"init container delete pod", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		pod := seedPod(t, ctx, kc, "api-1", "node-1")
		return func() { handleInitContainerFailure(ctx, deps, pod, "init", "Error") }
	}},
	{"scale up", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		seedDeployment(t, ctx, kc, 2)
		deps.Metrics = &mockMetrics{cpu: 0.95}
		return func() { EvaluateAndScale(ctx, deps) }
	}},
	{"scale down", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		seedDeployment(t, ctx, kc, 3)
		deps.Metrics = &mockMetrics{cpu: 0.05}
		return func() { EvaluateAndScale(ctx, deps) }
	}},
	{"cleanup evicted pods", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "gone-1", Namespace: "default"},
			Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}}
		_, err := kc.CoreV1().Pods("default").Create(ctx, pod, metav1.CreateOptions{})
		mustCreate(t, err)
		return func() { CleanupEvictedPods(ctx, deps) }
	}},
	{"cleanup old failed jobs", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		mk := func(name string, age time.Duration) *batchv1.Job {
			j := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default",
				CreationTimestamp: metav1.NewTime(time.Now().Add(-age)),
				OwnerReferences:   []metav1.OwnerReference{{Kind: "CronJob", Name: "nightly"}}},
				Status: batchv1.JobStatus{Failed: 1, Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: "True"}}}}
			_, err := kc.BatchV1().Jobs("default").Create(ctx, j, metav1.CreateOptions{})
			mustCreate(t, err)
			return j
		}
		mk("nightly-old", 2*time.Hour)
		current := mk("nightly-new", time.Minute)
		return func() { handleFailedJob(ctx, deps, current) }
	}},
	{"rollback stuck rollout", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		d := seedDeployment(t, ctx, kc, 2)
		d.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing,
			Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded"}}
		for rev, img := range map[string]string{"1": "api:v1", "2": "api:v2"} {
			rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "api-" + rev, Namespace: "default",
				Annotations:     map[string]string{"deployment.kubernetes.io/revision": rev},
				OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "api"}}},
				Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "app", Image: img}}}}}}
			_, err := kc.AppsV1().ReplicaSets("default").Create(ctx, rs, metav1.CreateOptions{})
			mustCreate(t, err)
		}
		return func() { handleStuckRollout(ctx, deps, d) }
	}},
	{"node pressure cordon and evict", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		n := seedNode(t, ctx, kc, true, false)
		seedPod(t, ctx, kc, "api-1", "node-1")
		return func() { handleNodePressure(ctx, deps, n, n) }
	}},
	{"node pressure resolved uncordon", func(t *testing.T, ctx context.Context, deps *Deps, kc *fake.Clientset) func() {
		n := seedNode(t, ctx, kc, false, true)
		return func() { handleNodePressure(ctx, deps, n, n) }
	}},
}

// runDriver builds fresh deps, lets configure adjust them, seeds the
// cluster, then records the writes the driver sends.
func runDriver(t *testing.T, d mutatingDriver, configure func(*Deps)) []string {
	t.Helper()
	ctx := context.Background()
	deps, kc := newHandlerTestDeps(t)
	openGuardrails(deps)
	deps.NodeName = "node-1"
	configure(deps)
	run := d.setup(t, ctx, deps, kc)
	rec := &mutationRecorder{}
	rec.install(kc)
	run()
	return rec.all()
}

// TestGate_FixModeOpenGuardrails_Mutates is the control: without it, every
// "no mutation" assertion below would also pass for a driver that never
// reaches its write at all.
func TestGate_FixModeOpenGuardrails_Mutates(t *testing.T) {
	for _, d := range mutatingDrivers {
		t.Run(d.name, func(t *testing.T) {
			got := runDriver(t, d, func(deps *Deps) { deps.Policy().Mode = policy.Fix })
			if len(got) == 0 {
				t.Fatal("expected at least one write in fix mode with open guardrails, got none")
			}
		})
	}
}

func TestGate_NoMutationOutsideFixOrWhenBlocked(t *testing.T) {
	states := []struct {
		name      string
		configure func(*Deps)
	}{
		{"observe", func(deps *Deps) { deps.Policy().Mode = policy.Observe }},
		{"suggest", func(deps *Deps) { deps.Policy().Mode = policy.Suggest }},
		{"dry-run", func(deps *Deps) { deps.Policy().Mode = policy.DryRun }},
		{"unknown mode", func(deps *Deps) { deps.Policy().Mode = policy.Mode("bogus") }},
		{"fix, quiet hours", func(deps *Deps) {
			deps.Policy().Mode = policy.Fix
			deps.QuietHours = NewQuietHours("00:00-00:01,00:01-00:00")
		}},
		{"fix, blast radius exhausted", func(deps *Deps) {
			deps.Policy().Mode = policy.Fix
			deps.BlastRadius = NewBlastRadiusTracker(0, time.Hour)
		}},
		{"fix, rate limit exhausted", func(deps *Deps) {
			deps.Policy().Mode = policy.Fix
			deps.Limiter = ratelimit.NewActionLimiter(0, time.Hour)
			deps.HousekeepingLimiter = ratelimit.NewActionLimiter(0, time.Hour)
		}},
		{"fix, no rate limiter", func(deps *Deps) {
			deps.Policy().Mode = policy.Fix
			deps.Limiter, deps.HousekeepingLimiter = nil, nil
		}},
	}
	// Housekeeping has its own budget, so the blast radius does not stop it
	// (ISS-025); every other state must.
	housekeeping := map[string]bool{"cleanup evicted pods": true, "cleanup old failed jobs": true}
	for _, s := range states {
		for _, d := range mutatingDrivers {
			if s.name == "fix, blast radius exhausted" && housekeeping[d.name] {
				continue
			}
			t.Run(s.name+"/"+d.name, func(t *testing.T) {
				if got := runDriver(t, d, s.configure); len(got) != 0 {
					t.Fatalf("expected no writes, got %v", got)
				}
			})
		}
	}
}

// ADR-002: outside the fix scope the gate only describes the change, in fix
// mode with open guardrails too. Node actions are cluster-scoped and still
// pass, so every driver may write to nodes and to nothing else.
func TestGate_OutsideFixScopeOnlySuggests(t *testing.T) {
	outside := func(deps *Deps) {
		deps.Policies = policy.Static(deps.Policy().WithFixOverride([]string{}))
		deps.Policy().Mode = policy.Fix
	}
	for _, d := range mutatingDrivers {
		t.Run(d.name, func(t *testing.T) {
			for _, w := range runDriver(t, d, outside) {
				if !strings.Contains(w, " nodes/") {
					t.Fatalf("write outside the fix scope: %s", w)
				}
			}
		})
	}

	deps, _ := newHandlerTestDeps(t)
	openGuardrails(deps)
	outside(deps)
	called := 0
	m := mutation{Namespace: "default", Workload: "api", ActionType: "delete_pod", SuggestMsg: "delete the pod",
		Apply: func() error { called++; return nil }}
	outcome, msg := applyMutation(context.Background(), deps, m)
	if outcome != gateSuggested || called != 0 || !strings.Contains(msg, "outside the fix scope") {
		t.Fatalf("namespaced change: %v %q, applied %d times", outcome, msg, called)
	}
	m.Namespace = ""
	if outcome, _ := applyMutation(context.Background(), deps, m); outcome != gateApplied || called != 1 {
		t.Fatalf("cluster-scoped change: %v, applied %d times", outcome, called)
	}
	deps.Policy().Mode = policy.Observe
	m.Namespace = "default"
	if outcome, _ := applyMutation(context.Background(), deps, m); outcome != gateSkipped {
		t.Fatalf("observe mode stays silent outside the fix scope: %v", outcome)
	}
}

func TestGate_DryRunRecordsSimulation(t *testing.T) {
	for _, d := range mutatingDrivers {
		t.Run(d.name, func(t *testing.T) {
			var log *DryRunLog
			runDriver(t, d, func(deps *Deps) {
				deps.Policy().Mode = policy.DryRun
				log = deps.DryRunLog
			})
			if len(log.Recent(100)) == 0 {
				t.Fatal("expected the dry-run log to record the simulated action")
			}
		})
	}
}

func TestApplyMutation_ApplyErrorIsFailed(t *testing.T) {
	deps, _ := newHandlerTestDeps(t)
	openGuardrails(deps)
	deps.Policy().Mode = policy.Fix
	outcome, msg := applyMutation(context.Background(), deps, mutation{
		Namespace: "default", Workload: "api", ActionType: "delete_pod",
		Apply: func() error { return errors.New("forbidden") },
	})
	if outcome != gateFailed {
		t.Fatalf("expected gateFailed, got %v (%q)", outcome, msg)
	}
	if !strings.Contains(msg, "forbidden") {
		t.Errorf("expected the API error in the message, got %q", msg)
	}
}

// ISS-023: the rollback target must not depend on the order ReplicaSets are listed in.
func TestRollbackDeployment_PreviousRevisionIndependentOfListOrder(t *testing.T) {
	for _, names := range [][2]string{{"api-a", "api-b"}, {"api-b", "api-a"}} {
		t.Run(names[0]+"-is-rev2", func(t *testing.T) {
			ctx := context.Background()
			deps, kc := newHandlerTestDeps(t)
			openGuardrails(deps)
			seedDeployment(t, ctx, kc, 2)
			for i, rev := range []string{"2", "1"} {
				rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: names[i], Namespace: "default",
					Annotations:     map[string]string{"deployment.kubernetes.io/revision": rev},
					OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "api"}}},
					Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "app", Image: "api:v" + rev}}}}}}
				_, err := kc.AppsV1().ReplicaSets("default").Create(ctx, rs, metav1.CreateOptions{})
				mustCreate(t, err)
			}

			msg := rollbackDeployment(ctx, deps, "default", "api", nil)

			d, err := kc.AppsV1().Deployments("default").Get(ctx, "api", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := d.Spec.Template.Spec.Containers; len(got) != 1 || got[0].Image != "api:v1" {
				t.Fatalf("expected rollback to api:v1, got %+v (msg %q)", got, msg)
			}
			if d.Annotations["auto-agent.io/rollback-to"] != "1" {
				t.Errorf("expected rollback-to=1, got %q", d.Annotations["auto-agent.io/rollback-to"])
			}
		})
	}
}

// ISS-013, constraint 6: field-level writes are merge patches, so they cannot
// overwrite a change another controller made between our read and our write.
func TestWrites_ScaleAndNodeActionsPatchNotUpdate(t *testing.T) {
	patchers := map[string]bool{"scale up": true, "scale down": true,
		"node pressure cordon and evict": true, "node pressure resolved uncordon": true}
	for _, d := range mutatingDrivers {
		if !patchers[d.name] {
			continue
		}
		t.Run(d.name, func(t *testing.T) {
			got := runDriver(t, d, func(deps *Deps) { deps.Policy().Mode = policy.Fix })
			patched := false
			for _, a := range got {
				if strings.HasPrefix(a, "update ") {
					t.Errorf("blind full-object update: %s", a)
				}
				if strings.HasPrefix(a, "patch ") {
					patched = true
				}
			}
			if !patched {
				t.Errorf("expected a patch, got %v", got)
			}
		})
	}
}

// ISS-013: rollback replaces the whole template, so it must re-read and retry
// when the deployment changed underneath it, and it must drop
// pod-template-hash as `kubectl rollout undo` does.
func TestRollbackDeployment_RetriesOnConflict(t *testing.T) {
	ctx := context.Background()
	deps, kc := newHandlerTestDeps(t)
	openGuardrails(deps)
	seedDeployment(t, ctx, kc, 2)
	for _, rev := range []string{"1", "2"} {
		rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "api-" + rev, Namespace: "default",
			Annotations:     map[string]string{"deployment.kubernetes.io/revision": rev},
			OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "api"}}},
			Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "api", "pod-template-hash": "h" + rev}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "api:v" + rev}}}}}}
		_, err := kc.AppsV1().ReplicaSets("default").Create(ctx, rs, metav1.CreateOptions{})
		mustCreate(t, err)
	}
	conflicts := 0
	kc.PrependReactor("update", "deployments", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if conflicts == 0 {
			conflicts++
			return true, nil, apierrors.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, "api", errors.New("changed"))
		}
		return false, nil, nil
	})

	msg := rollbackDeployment(ctx, deps, "default", "api", nil)

	d, err := kc.AppsV1().Deployments("default").Get(ctx, "api", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if conflicts != 1 || d.Spec.Template.Spec.Containers[0].Image != "api:v1" {
		t.Fatalf("expected one conflict then rollback to api:v1, got conflicts=%d image=%s msg=%q",
			conflicts, d.Spec.Template.Spec.Containers[0].Image, msg)
	}
	if _, ok := d.Spec.Template.Labels["pod-template-hash"]; ok {
		t.Errorf("pod-template-hash must be stripped from the rolled back template: %v", d.Spec.Template.Labels)
	}
}

// ISS-022: simulating in dry-run must not spend the real blast-radius budget,
// or switching to fix within the hour starts with the budget already gone.
func TestDryRun_DoesNotSpendBlastRadius(t *testing.T) {
	deps, _ := newHandlerTestDeps(t)
	openGuardrails(deps)
	deps.BlastRadius = NewBlastRadiusTracker(1, time.Hour)
	deps.Policy().Mode = policy.DryRun
	for _, ns := range []string{"a", "b", "c"} {
		SimulateAction(deps, ns, "api", "p", nil, "CrashLoopBackOff", "delete_pod", "deleted pod")
	}
	if got := deps.BlastRadius.AffectedNamespaces(); got != 0 {
		t.Fatalf("dry-run recorded %d namespaces against the blast radius, want 0", got)
	}
	if !deps.BlastRadius.AllowAction("a") {
		t.Fatal("first real action after dry-run was refused")
	}
}

// mergePatch only receives plain maps; a value JSON cannot encode is a
// programming error and must fail loudly rather than send a broken patch.
func TestMergePatch_PanicsOnUnencodable(t *testing.T) {
	if got := string(mergePatch(map[string]any{"spec": map[string]any{"replicas": 3}})); got != `{"spec":{"replicas":3}}` {
		t.Fatalf("got %s", got)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic for an unencodable value")
		}
	}()
	mergePatch(map[string]any{"bad": make(chan int)})
}

func TestGate_WaitsForInitialPolicies(t *testing.T) {
	deps, _ := newHandlerTestDeps(t)
	openGuardrails(deps)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dyn := dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "autoagent.io", Version: "v1alpha1", Resource: "autoremediationpolicies"}: "AutoRemediationPolicyList",
	})
	dyn.PrependReactor("list", "*", func(k8stesting.Action) (bool, runtime.Object, error) {
		<-ctx.Done()
		return true, nil, ctx.Err()
	})
	crd.StartController(ctx, dyn, deps.CRDStore)
	deps.Policy().Mode = policy.Fix
	out, msg := applyMutation(context.Background(), deps, mutation{Namespace: "default", Apply: func() error { t.Fatal("applied before policy sync"); return nil }})
	if out != gateBlocked || !strings.Contains(msg, "initial remediation policies") {
		t.Fatalf("decision: %v %q", out, msg)
	}
	if policyChecks(deps, "default").Pass || !strings.Contains(SimulateAction(deps, "default", "app", "", nil, "reason", "scale", "scale"), "initial remediation policies") {
		t.Fatal("preview should block too")
	}
}

func TestGate_CancelledTerm(t *testing.T) {
	deps, _ := newHandlerTestDeps(t)
	openGuardrails(deps)
	deps.Policy().Mode = policy.Fix
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, msg := applyMutation(ctx, deps, mutation{Namespace: "default", Apply: func() error { t.Fatal("applied after cancellation"); return nil }})
	if out != gateBlocked || !strings.Contains(msg, "cancelled") {
		t.Fatalf("decision: %v %q", out, msg)
	}
}

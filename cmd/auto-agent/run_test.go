package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/supersaiyane/auto-agent-k8s/internal/config"
	"github.com/supersaiyane/auto-agent-k8s/internal/events"
	"github.com/supersaiyane/auto-agent-k8s/internal/httpapi"
	"github.com/supersaiyane/auto-agent-k8s/internal/kube"
	"github.com/supersaiyane/auto-agent-k8s/internal/leader"
	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

type bootedAgent struct {
	dir    string // holds audit.jsonl and events.jsonl
	addr   string
	kube   *fake.Clientset
	cancel context.CancelFunc
	done   chan error
}

// boot starts run() against fake clients and waits for OnReady. prep runs
// before the agent starts: a fake clientset's reactors are not safe to
// change while it is in use.
func boot(t *testing.T, extra map[string]string, prep ...func(*fake.Clientset)) *bootedAgent {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{
		"POD_NAME":               "agent-0",
		"POD_NAMESPACE":          "auto-agent",
		"NODE_NAME":              "node-a",
		"LEADER_LEASE_NAMESPACE": "auto-agent",
		"AUDIT_LOG_PATH":         dir + "/audit.jsonl",
		"LOG_STORE":              "none",
	}
	for k, v := range extra {
		env[k] = v
	}
	conf := config.Load(func(k string) string { return env[k] })
	dyn := dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "autoagent.io", Version: "v1alpha1", Resource: "autoremediationpolicies"}: "AutoRemediationPolicyList",
	})

	a := &bootedAgent{dir: dir, addr: freeAddr(t), kube: fake.NewClientset(), done: make(chan error, 1)}
	for _, p := range prep {
		p(a.kube)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	t.Cleanup(cancel)
	ready := make(chan struct{})
	go func() {
		a.done <- run(ctx, conf, Clients{Kube: a.kube, Dynamic: dyn, HTTP: &http.Client{Timeout: time.Second}},
			RunOptions{HTTPAddr: a.addr, EventsPath: dir + "/events.jsonl", OnReady: func() { close(ready) },
				ForwardEvery: 100 * time.Millisecond})
	}()
	select {
	case <-ready:
	case err := <-a.done:
		t.Fatalf("run returned before ready: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("agent did not become ready")
	}
	return a
}

// stop ends the context and expects a clean, prompt return.
func (a *bootedAgent) stop(t *testing.T) {
	t.Helper()
	a.cancel()
	select {
	case err := <-a.done:
		if err != nil {
			t.Fatalf("clean shutdown returns nil, got %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("run did not return after the context ended")
	}
}

// PLAN-002 9.6: the whole agent boots against fake clients, reports ready,
// and shuts down cleanly when its context ends.
func TestRun_BootsReadyAndShutsDown(t *testing.T) {
	a := boot(t, nil)
	url := fmt.Sprintf("http://%s/readyz", a.addr)
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("/readyz never returned 200 (last err %v)", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	a.stop(t)
}

// ISS-054: a fix in flight when shutdown starts is still in the audit log.
// The pod delete blocks in the API call until the context has ended, so
// without the wait for handlers the audit log would close first.
func TestRun_ShutdownKeepsTheAuditOfAnActionInFlight(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	a := boot(t, map[string]string{"AUTO_MODE": "fix", "WATCH_NAMESPACES": "default", "FIX_NAMESPACES": "default"},
		func(kc *fake.Clientset) {
			kc.PrependReactor("delete", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
				once.Do(func() { close(entered) })
				<-release
				return true, nil, nil
			})
		})
	ctx := context.Background()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "crasher", Namespace: "default"},
		Spec:   corev1.PodSpec{NodeName: "node-a", Containers: []corev1.Container{{Name: "app", Image: "busybox"}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning}}
	if _, err := a.kube.CoreV1().Pods("default").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // let the informer see the pod before it changes
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", RestartCount: 5,
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}
	if _, err := a.kube.CoreV1().Pods("default").UpdateStatus(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("the crashloop fix never reached the API server")
	}
	a.cancel()
	time.Sleep(200 * time.Millisecond) // shutdown is under way while the delete is still in flight
	close(release)
	select {
	case err := <-a.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("run did not return")
	}
	audit, err := os.ReadFile(a.dir + "/audit.jsonl")
	if err != nil || !strings.Contains(string(audit), "delete_pod") || !strings.Contains(string(audit), "crasher") {
		t.Fatalf("the in-flight action is missing from the audit log (%v):\n%s", err, audit)
	}
}

// With short intervals the leader loops run every check against the fake
// API server, with every optional integration configured.
func TestRun_LeaderLoopsRunWithIntegrations(t *testing.T) {
	a := boot(t, map[string]string{
		"SCALE_INTERVAL":   "100ms",
		"JOB_INTERVAL":     "100ms",
		"QUOTA_INTERVAL":   "100ms",
		"HEALTH_INTERVAL":  "100ms",
		"LEARNING_ENABLED": "true",
		"TICKETS_ENABLED":  "true",
		"TICKETS_PROVIDER": "jira",
		"GIT_TOKEN":        "synthetic",
		"GITOPS_REPO":      "o/r",
		"GITOPS_PROVIDER":  "gitlab",
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		l, err := a.kube.CoordinationV1().Leases("auto-agent").Get(context.Background(), "auto-agent-leader", metav1.GetOptions{})
		if err == nil && l.Spec.HolderIdentity != nil && *l.Spec.HolderIdentity == "agent-0" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the single replica never took the lease (last err %v)", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond) // several ticks of every loop as leader
	a.stop(t)
}

func TestIntegrationSelection(t *testing.T) {
	load := func(env map[string]string) config.Config { return config.Load(func(k string) string { return env[k] }) }
	if newGitOps(load(nil), nil) != nil {
		t.Fatal("no gitops client without a token and repo")
	}
	if newGitOps(load(map[string]string{"GIT_TOKEN": "x", "GITOPS_REPO": "o/r"}), nil) == nil {
		t.Fatal("github is the default gitops provider")
	}
	if newTicketer(load(nil), nil) != nil {
		t.Fatal("tickets are off by default")
	}
	for _, p := range []string{"jira", "github", "other"} {
		if newTicketer(load(map[string]string{"TICKETS_ENABLED": "true", "TICKETS_PROVIDER": p}), nil) == nil {
			t.Fatalf("provider %q yields a ticketer", p)
		}
	}
	if hostname() == "" {
		t.Fatal("hostname is never empty")
	}
	both := policy.NamespaceSet("a", "b")
	if got := scopeSummary(&policy.Policy{WatchNamespaces: both, FixNamespaces: both, FixCeiling: policy.NamespaceSet("a")}); got != "watch=a,b fix=a anywhere=false" {
		t.Fatalf("scopeSummary: %s", got)
	}
	if got := scopeSummary(&policy.Policy{WatchAll: true}); got != "watch=all non-system namespaces fix= anywhere=false" {
		t.Fatalf("scopeSummary: %s", got)
	}
}

// ADR-001: an unknown role, or a node agent that cannot reach a controller,
// stops at start instead of running half configured.
func TestRun_RejectsBadRoleSettings(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"unknown role":       {"AGENT_ROLE": "everything"},
		"node without link":  {"AGENT_ROLE": "node", "INTERNAL_TOKEN": "x"},
		"node without token": {"AGENT_ROLE": "node", "CONTROLLER_URL": "http://controller"},
	} {
		conf := config.Load(func(k string) string { return env[k] })
		if err := run(context.Background(), conf, Clients{Kube: fake.NewClientset()}, RunOptions{}); err == nil {
			t.Errorf("%s: run must refuse to start", name)
		}
	}
}

// ISS-079: a port already in use stops the start instead of leaving an
// agent with no probes or API that still says it is ready.
func TestRun_PortInUseFailsStart(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conf := config.Load(func(k string) string {
		return map[string]string{"AGENT_ROLE": "controller", "POD_NAMESPACE": "auto-agent", "LOG_STORE": "none",
			"AUDIT_LOG_PATH": t.TempDir() + "/audit.jsonl"}[k]
	})
	dyn := dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "autoagent.io", Version: "v1alpha1", Resource: "autoremediationpolicies"}: "AutoRemediationPolicyList",
	})
	ready := false
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = run(ctx, conf, Clients{Kube: fake.NewClientset(), Dynamic: dyn, HTTP: &http.Client{Timeout: time.Second}},
		RunOptions{HTTPAddr: ln.Addr().String(), EventsPath: t.TempDir() + "/events.jsonl", OnReady: func() { ready = true }})
	if err == nil || !strings.Contains(err.Error(), "listen on") || ready {
		t.Fatalf("run with the port taken: err=%v ready=%v", err, ready)
	}
}

// ADR-001, PLAN-002 11.1: a finding made by a node agent appears in the
// controller's event log, and the node agent serves no dashboard.
func TestRun_NodeAgentForwardsToController(t *testing.T) {
	controller := boot(t, map[string]string{"AGENT_ROLE": "controller", "INTERNAL_TOKEN": "node-secret", "DASHBOARD_TOKEN": "dash"})
	node := boot(t, map[string]string{"AGENT_ROLE": "node", "INTERNAL_TOKEN": "node-secret",
		"CONTROLLER_URL": "http://" + controller.addr, "NODE_NAME": "node-a", "POD_NAME": "agent-node-a"})

	if resp, err := http.Get("http://" + node.addr + "/api/status"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a node agent serves no API: %v %v", resp, err)
	}

	ctx := context.Background()
	p := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "api-1", Namespace: "default"},
		Spec:       corev1.PodSpec{NodeName: "node-a", Containers: []corev1.Container{{Name: "app", Image: "app:v1"}}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	if _, err := node.kube.CoreV1().Pods("default").Create(ctx, p, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", RestartCount: 5,
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}
	if _, err := node.kube.CoreV1().Pods("default").UpdateStatus(ctx, p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(15 * time.Second)
	for {
		evs := controllerEvents(t, controller.addr, "dash")
		found := false
		for _, e := range evs {
			if e.Reason == "CrashLoopBackOff" && e.Node == "node-a" {
				found = true
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the node agent's finding never reached the controller; controller has %+v", evs)
		}
		time.Sleep(100 * time.Millisecond)
	}
	node.stop(t)
	controller.stop(t)
}

func controllerEvents(t *testing.T, addr, token string) []events.Event {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/api/events?limit=100", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var out []events.Event
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil
	}
	return out
}

type fakeElector struct {
	leads bool
	id    string
}

func (f fakeElector) IsLeader() bool { return f.leads }
func (f fakeElector) Leader() string { return f.id }

// ADR-001: the standby finds the leader by its pod name and pod IP, and
// caches the answer until the leader changes.
func TestLeaderTarget(t *testing.T) {
	kc := fake.NewClientset(
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ctrl-a", Namespace: "auto-agent"}, Status: corev1.PodStatus{PodIP: "10.1.2.3"}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ctrl-new", Namespace: "auto-agent"}},
	)
	for _, tc := range []struct {
		name    string
		el      fakeElector
		want    string
		wantErr bool
	}{
		{"this pod leads", fakeElector{leads: true}, "", false},
		{"no leader yet", fakeElector{}, "", true},
		{"leader found", fakeElector{id: "ctrl-a"}, "http://10.1.2.3:9090", false},
		{"leader has no IP", fakeElector{id: "ctrl-new"}, "", true},
		{"leader pod missing", fakeElector{id: "ctrl-gone"}, "", true},
	} {
		got, err := newLeaderTarget(kc, "auto-agent", "9090", tc.el)()
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("%s: got %q err %v", tc.name, got, err)
		}
	}

	target := newLeaderTarget(kc, "auto-agent", "9090", fakeElector{id: "ctrl-a"})
	if _, err := target(); err != nil {
		t.Fatal(err)
	}
	reads := len(kc.Actions())
	if got, _ := target(); got != "http://10.1.2.3:9090" || len(kc.Actions()) != reads {
		t.Fatal("the same leader is answered from the cache")
	}
	if httpPort(":8080") != "8080" || httpPort("127.0.0.1:1234") != "1234" || httpPort("bad") != "8080" {
		t.Fatal("httpPort")
	}
}

// ISS-059: the leader finds the standby controllers to copy its log to.
func TestPeerResolver(t *testing.T) {
	ctrl := func(name, ip string, phase corev1.PodPhase, app string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "auto-agent", Labels: map[string]string{"app": app}},
			Status: corev1.PodStatus{PodIP: ip, Phase: phase}}
	}
	kc := fake.NewClientset(
		ctrl("ctrl-self", "10.0.0.1", corev1.PodRunning, "auto-agent-controller"),
		ctrl("ctrl-peer", "10.0.0.2", corev1.PodRunning, "auto-agent-controller"),
		ctrl("ctrl-starting", "", corev1.PodPending, "auto-agent-controller"),
		ctrl("ctrl-done", "10.0.0.4", corev1.PodSucceeded, "auto-agent-controller"),
		ctrl("node-agent", "10.0.0.5", corev1.PodRunning, "auto-agent"),
	)
	peers, err := newPeerResolver(kc, "auto-agent", "ctrl-self", "8080")()
	if err != nil || len(peers) != 1 || peers[0] != "http://10.0.0.2:8080" {
		t.Fatalf("peers %v err %v", peers, err)
	}
}

// ISS-037: a policy's ticketing provider uses the agent's own credentials,
// and nothing when tickets are off or that provider has none.
func TestTicketerFor(t *testing.T) {
	if ticketerFor(config.Config{}, nil) != nil {
		t.Fatal("tickets off: no factory")
	}
	f := ticketerFor(config.Config{TicketsEnabled: true, GitHubToken: "x", GitHubRepo: "corp/default"}, nil)
	if f("github", "corp/payments") == nil || f("github", "") == nil {
		t.Fatal("github with a token builds a ticketer")
	}
	if f("jira", "OPS") != nil || f("linear", "x") != nil {
		t.Fatal("no jira credentials, unknown provider: nil")
	}
	j := ticketerFor(config.Config{TicketsEnabled: true, JiraToken: "x", JiraBaseURL: "https://jira.corp.test", JiraProjectKey: "OPS"}, nil)
	if j("jira", "") == nil || j("github", "a/b") != nil {
		t.Fatal("jira with credentials builds; github without a token does not")
	}
}

// ISS-012: images.mirror on needs a prefix, an allowlist and the webhook;
// anything less stops the start.
func TestImageMirror(t *testing.T) {
	if m, err := imageMirror(config.Config{}); err != nil || m.Enabled() {
		t.Fatal("off by default")
	}
	withWebhook := config.Webhook{CertFile: "/c", KeyFile: "/k"}
	cases := []struct {
		name string
		conf config.Config
		want string
	}{
		{"no prefix", config.Config{ImageMirrorEnabled: true, ImageMirrorAllowList: []string{"docker.io/"}, Webhook: withWebhook}, "PREFIX"},
		{"no allowlist", config.Config{ImageMirrorEnabled: true, ImageMirrorPrefix: "m/", Webhook: withWebhook}, "ALLOWLIST"},
		{"no webhook", config.Config{ImageMirrorEnabled: true, ImageMirrorPrefix: "m/", ImageMirrorAllowList: []string{"docker.io/"}}, "webhook"},
	}
	for _, c := range cases {
		if _, err := imageMirror(c.conf); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	m, err := imageMirror(config.Config{ImageMirrorEnabled: true, ImageMirrorPrefix: "m/", ImageMirrorAllowList: []string{"docker.io/"}, Webhook: withWebhook})
	if err != nil || !m.Enabled() {
		t.Fatalf("complete settings: %+v %v", m, err)
	}
}

// ISS-091: a refused approval names its reason once, and still maps to the
// server's sentinel so it gets the right status code.
func TestApprovalErr_KeepsTheReasonOnceAndTheStatus(t *testing.T) {
	if !errors.Is(approvalErr(kube.ErrApprovalStale), httpapi.ErrApprovalConflict) {
		t.Fatal("stale approval must return conflict")
	}
	decided := fmt.Errorf("%w: %s", kube.ErrApprovalDecided, "approved")
	got := approvalErr(decided)
	if got.Error() != "approval already decided: approved" {
		t.Fatalf("message %q repeats or loses the reason", got.Error())
	}
	if !errors.Is(got, httpapi.ErrApprovalConflict) || !errors.Is(got, kube.ErrApprovalDecided) {
		t.Fatal("a decided approval must match both the server and the queue sentinel")
	}
	unknown := approvalErr(kube.ErrApprovalUnknown)
	if !errors.Is(unknown, httpapi.ErrApprovalNotFound) || unknown.Error() != kube.ErrApprovalUnknown.Error() {
		t.Fatalf("unknown approval: %v", unknown)
	}
	other := errors.New("boom")
	if approvalErr(other) != other || approvalErr(nil) != nil {
		t.Fatal("other errors and nil pass through")
	}
}

// The approval adapter (PLAN-002 phase 15) maps the kube queue to the HTTP
// server: list, approve, reject and the approver check, with the queue's
// errors turned into the server's status errors.
func TestApprovalsAdapter(t *testing.T) {
	if approvalsFor(&agent{rl: roles{node: true}}) != nil {
		t.Fatal("node agents serve no approval queue")
	}
	a := &agent{rl: roles{controller: true}, deps: &kube.Deps{Approvals: kube.NewApprovals(time.Minute, []string{"slack:U1"})}}
	api := approvalsFor(a)
	if items := api.List(); len(items) != 0 {
		t.Fatalf("an empty queue lists nothing: %+v", items)
	}
	a.le = &leader.Elector{}
	if _, err := api.Approve(t.Context(), "nope", "slack:U1"); !errors.Is(err, httpapi.ErrApprovalConflict) {
		t.Fatalf("standby reached the queue: %v", err)
	}
	a.le = leader.Start(t.Context(), fake.NewSimpleClientset(), "agent", "approval", "controller")
	deadline := time.Now().Add(5 * time.Second)
	for !a.le.IsLeader() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := api.Approve(context.Background(), "nope", "slack:U1"); !errors.Is(err, httpapi.ErrApprovalNotFound) {
		t.Fatalf("approving an unknown id is not found: %v", err)
	}
	if err := api.Reject("nope", "slack:U1"); !errors.Is(err, httpapi.ErrApprovalNotFound) {
		t.Fatalf("rejecting an unknown id is not found: %v", err)
	}
	if !api.IsApprover("slack:U1") || api.IsApprover("slack:U2") {
		t.Fatal("only listed users are approvers")
	}
}

// A setting the agent cannot work with stops the start with an error that
// names it, instead of an agent that runs without it.
func TestRun_BadSettingsStopTheStart(t *testing.T) {
	for name, extra := range map[string]map[string]string{
		"webhook certificate missing": {"WEBHOOK_CERT_FILE": "/does/not/exist.crt", "WEBHOOK_KEY_FILE": "/does/not/exist.key"},
		"prometheus without a URL":    {"METRICS_PROVIDER": "prometheus"},
	} {
		env := map[string]string{"POD_NAME": "agent-0", "POD_NAMESPACE": "auto-agent", "NODE_NAME": "node-a",
			"LEADER_LEASE_NAMESPACE": "auto-agent", "AUDIT_LOG_PATH": t.TempDir() + "/audit.jsonl", "LOG_STORE": "none"}
		for k, v := range extra {
			env[k] = v
		}
		conf := config.Load(func(k string) string { return env[k] })
		dyn := dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
			{Group: "autoagent.io", Version: "v1alpha1", Resource: "autoremediationpolicies"}: "AutoRemediationPolicyList",
		})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err := run(ctx, conf, Clients{Kube: fake.NewClientset(), Dynamic: dyn, HTTP: &http.Client{Timeout: time.Second}},
			RunOptions{HTTPAddr: freeAddr(t), EventsPath: t.TempDir() + "/events.jsonl"})
		cancel()
		if err == nil {
			t.Errorf("%s: run must refuse to start", name)
		}
	}
}

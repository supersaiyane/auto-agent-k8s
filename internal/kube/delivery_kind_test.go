//go:build kindsafety

package kube

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/supersaiyane/auto-agent-k8s/internal/alertmanager"
	"github.com/supersaiyane/auto-agent-k8s/internal/httpx/httpxtest"
	"github.com/supersaiyane/auto-agent-k8s/internal/integrations"
	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
	"github.com/supersaiyane/auto-agent-k8s/internal/slack"
)

func TestKindDelivery(t *testing.T) {
	_, client := recoveryConfig(t)
	deliveryChecks(t, client, false)
}

func TestSafetyDelivery(t *testing.T) {
	deliveryChecks(t, fake.NewSimpleClientset(), true)
}

// TEST-09 uses separate local listeners. No real credentials or third party
// endpoints are involved, including for the GitHub search and create calls.
func deliveryChecks(t *testing.T, c kubernetes.Interface, offline bool) {
	const ns = "recovery-fixture"
	ctx := t.Context()
	var phase atomic.Int32
	var slackOK, alertsOK, issuesOK, timeout atomic.Int32
	receiver := func(fn http.HandlerFunc) *httpxtest.Server {
		s := httpxtest.New(func(w http.ResponseWriter, r *http.Request) {
			if phase.Load() == 0 {
				httpxtest.JSON(w, 503, "{}")
				return
			}
			fn(w, r)
		})
		t.Cleanup(s.Close)
		return s
	}
	chat := receiver(func(w http.ResponseWriter, r *http.Request) {
		if phase.Load() == 1 {
			timeout.Add(1)
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			return
		}
		slackOK.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	alerts := receiver(func(w http.ResponseWriter, _ *http.Request) {
		alertsOK.Add(1)
		httpxtest.JSON(w, 200, "{}")
	})
	tickets := receiver(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			httpxtest.JSON(w, 200, `{"total_count":0,"items":[]}`)
			return
		}
		issuesOK.Add(1)
		httpxtest.JSON(w, 201, `{"number":1,"html_url":"https://example.test/issues/1"}`)
	})
	h := newFindingHarness(t)
	d := h.deps
	t.Cleanup(d.Dedup.Stop)
	d.Client = c
	p := d.Policy()
	p.WatchNamespaces = policy.NamespaceSet(ns)
	p.Mode = policy.Suggest
	sender := &deliverySlack{SlackPoster: slack.New(chat.URL+"/notify", 1, chat.Client(time.Second))}
	d.Slack = sender
	d.AlertManager = alertmanager.New(alerts.URL, alerts.Client(time.Second))
	d.Ticketer = integrations.NewGitHubIssues("fixture", "demo/example", tickets.Client(time.Second))
	steps := []struct {
		name                         string
		slack, alerts, tickets, slow int32
	}{
		{"all-down", 0, 0, 0, 0},
		{"chat-slow", 0, 1, 1, 1},
		{"all-ready", 1, 2, 2, 1},
	}
	for i, step := range steps {
		name := step.name
		start := len(tickets.Requests())
		phase.Store(int32(i))
		stalledDeliveryTarget(t, c, ns, name, offline)
		for range 3 {
			CheckStuckRollouts(ctx, d)
		}
		incidents := recordedIncidents(h)
		if len(incidents) != i+1 {
			t.Fatalf("%s: incidents=%d", name, len(incidents))
		}
		seen := 0
		for _, incident := range incidents {
			if incident.Workload == name && incident.Reason == "RolloutStuck" {
				seen++
			}
		}
		if seen != 1 {
			t.Fatalf("%s: matching incidents=%d", name, seen)
		}
		posts := func(s *httpxtest.Server, count int, path string) {
			t.Helper()
			requests := s.Requests()
			if len(requests) != count {
				t.Fatalf("%s: %s received %d requests, expected %d", name, path, len(requests), count)
			}
			r := requests[count-1]
			if r.Method != http.MethodPost || r.Path != path || !strings.Contains(r.Body, name) {
				t.Fatalf("%s: wrong delivery to %s", name, path)
			}
		}
		posts(chat, i+1, "/notify")
		posts(alerts, i+1, "/api/v2/alerts")
		tr := tickets.Requests()
		if len(tr) != i+1+int(step.tickets) {
			t.Fatalf("%s: ticket requests=%d", name, len(tr))
		}
		lookup := tr[start]
		if lookup.Method != http.MethodGet || !strings.HasPrefix(lookup.Path, "/search/issues?") || !strings.Contains(lookup.Path, name) {
			t.Fatalf("%s: wrong issue search", name)
		}
		if i > 0 {
			posts(tickets, len(tr), "/repos/demo/example/issues")
		}
		if len(sender.results) != i+1 || (sender.results[i] == nil) != (step.slack > 0) || (i == 1 && !errors.Is(sender.results[i], context.DeadlineExceeded)) {
			t.Fatalf("%s: unexpected Slack result: %v", name, sender.results)
		}
		if slackOK.Load() != step.slack || alertsOK.Load() != step.alerts || issuesOK.Load() != step.tickets || timeout.Load() != step.slow {
			t.Fatalf("%s: unexpected successful deliveries or timeout", name)
		}
		t.Logf("%s: %d incidents, cumulative accepted Slack=%d alerts=%d tickets=%d, slow Slack calls=%d", name, len(incidents), slackOK.Load(), alertsOK.Load(), issuesOK.Load(), timeout.Load())
	}
}

func stalledDeliveryTarget(t *testing.T, c kubernetes.Interface, ns, name string, offline bool) {
	t.Helper()
	d := stuckDeployment(name)
	d.Namespace = ns
	if !offline {
		d.Status = apps.DeploymentStatus{}
	}
	labels := map[string]string{"app": name}
	d.Spec = apps.DeploymentSpec{Replicas: new(int32(1)), ProgressDeadlineSeconds: new(int32(6)), Selector: &meta.LabelSelector{MatchLabels: labels}, Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: labels}, Spec: core.PodSpec{Containers: []core.Container{{Name: "fixture", Image: "invalid.local/fixture:missing", ImagePullPolicy: core.PullNever}}}}}
	ds := c.AppsV1().Deployments(ns)
	_, err := ds.Create(t.Context(), d, meta.CreateOptions{})
	mustCreate(t, err)
	err = wait.PollUntilContextTimeout(t.Context(), time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		got, err := ds.Get(ctx, name, meta.GetOptions{})
		return err == nil && got.Status.ObservedGeneration == got.Generation && isRolloutStuck(got), err
	})
	if err != nil {
		t.Fatalf("%s: stalled rollout: %v", name, err)
	}
}

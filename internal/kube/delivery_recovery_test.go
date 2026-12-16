package kube

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/supersaiyane/auto-agent-k8s/internal/alertmanager"
	"github.com/supersaiyane/auto-agent-k8s/internal/httpx/httpxtest"
	"github.com/supersaiyane/auto-agent-k8s/internal/integrations"
	"github.com/supersaiyane/auto-agent-k8s/internal/slack"
)

// TEST-09: use real outbound clients with an isolated HTTP transport.
func TestDeliveryOutageAndRecovery(t *testing.T) {
	var available atomic.Bool
	server := httpxtest.New(func(w http.ResponseWriter, r *http.Request) {
		if !available.Load() {
			httpxtest.JSON(w, 503, "{}")
			return
		}
		if r.Method == http.MethodGet {
			httpxtest.JSON(w, 200, `{"items":[]}`)
			return
		}
		httpxtest.JSON(w, 201, `{"number":1,"html_url":"https://example.test/issues/1"}`)
	})
	defer server.Close()
	h := newFindingHarness(t, stuckDeployment("first"))
	defer h.deps.Dedup.Stop()
	client := server.Client(time.Second)
	h.deps.Slack = slack.New("http://chat.test/notify", 1, client)
	h.deps.AlertManager = alertmanager.New("http://alerts.test", client)
	h.deps.Ticketer = integrations.NewGitHubIssues("fixture", "demo/example", client)
	ctx := context.Background()
	scan := func() {
		CheckStuckRollouts(ctx, h.deps)
		CheckStuckRollouts(ctx, h.deps)
	}
	scan()
	if len(recordedIncidents(h)) != 1 || len(server.Requests()) != 3 {
		t.Fatalf("outage incidents=%d requests=%d", len(recordedIncidents(h)), len(server.Requests()))
	}
	available.Store(true)
	d := stuckDeployment("second")
	d.Status.Conditions[0].Message = "diagnostic token=sample-canary"
	if err := fakeOf(h).Tracker().Add(d); err != nil {
		t.Fatal(err)
	}
	scan()
	counts := map[string]int{}
	for _, r := range server.Requests() {
		if strings.Contains(r.Body, "sample-canary") {
			t.Fatal("unmasked notification or ticket")
		}
		if r.Method == http.MethodPost && strings.Contains(r.Body, "second") {
			counts[r.Host]++
		}
	}
	if len(recordedIncidents(h)) != 2 || len(server.Requests()) != 7 || counts["chat.test"] != 1 || counts["alerts.test"] != 1 || counts["api.github.com"] != 1 {
		t.Fatalf("recovery incidents=%d requests=%d posts=%v", len(recordedIncidents(h)), len(server.Requests()), counts)
	}
}

func TestAuditEvidenceRedaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	log := NewAuditLog(path)
	log.Record(AuditEntry{Action: "rollback", Detail: "password=sample-canary", Extras: map[string]string{"detail": "Bearer sample-canary"}})
	log.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "rollback") || strings.Contains(string(raw), "sample-canary") {
		t.Fatal("unsafe or missing audit detail")
	}
}

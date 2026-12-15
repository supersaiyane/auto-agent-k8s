package kube

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
	"github.com/supersaiyane/auto-agent-k8s/internal/ratelimit"
)

func TestSimulationCumulative(t *testing.T) {
	d, _ := newTestDeps(t)
	d.Policy().Mode = policy.DryRun
	d.DryRunLog = NewDryRunLog(1)
	d.Limiter = ratelimit.NewActionLimiter(1, time.Hour)
	d.HousekeepingLimiter = ratelimit.NewActionLimiter(1, time.Hour)
	d.BlastRadius = NewBlastRadiusTracker(1, time.Hour)
	m := mutation{Namespace: "default", Workload: "api", ActionType: "scale_up", SuccessMsg: "scale", Apply: func() error { t.Fatal("real write"); return nil }}
	for i, want := range []bool{true, false, true, false} {
		m.Housekeeping = i >= 2
		_, msg := applyMutation(context.Background(), d, m)
		if strings.Contains(msg, "blocked") == want {
			t.Errorf("step %d expected allow=%t got %s", i, want, msg)
		}
	}
	if d.Limiter.Count() != 0 || d.HousekeepingLimiter.Count() != 0 || d.BlastRadius.AffectedNamespaces() != 0 {
		t.Fatal("spent real capacity")
	}
}

func TestSimulationMatchesLiveSequence(t *testing.T) {
	for _, guard := range []string{"rate", "breaker", "blast", "missing", "spent"} {
		t.Run(guard, func(t *testing.T) {
			d, _ := newTestDeps(t)
			openGuardrails(d)
			d.Policy().FixNamespaces = policy.NamespaceSet("default", "other")
			d.Policy().FixCeiling = d.Policy().FixNamespaces
			d.Policy().WatchNamespaces = d.Policy().FixNamespaces
			switch guard {
			case "rate":
				d.Limiter = ratelimit.NewActionLimiter(1, time.Hour)
			case "breaker":
				d.Breaker = ratelimit.NewCircuitBreaker(2, time.Hour)
			case "blast":
				d.BlastRadius = NewBlastRadiusTracker(1, time.Hour)
			case "missing":
				d.Limiter = nil
			case "spent":
				d.Limiter = ratelimit.NewActionLimiter(1, time.Hour)
				if !d.Limiter.Allow() {
					t.Fatal("setup")
				}
			}
			d.HousekeepingLimiter = ratelimit.NewActionLimiter(1, time.Hour)
			d.Policy().Mode = policy.DryRun
			writes := 0
			base := mutation{Namespace: "default", Workload: "api", SuccessMsg: "repair", Apply: func() error { writes++; return nil }}
			second := base
			if guard == "blast" {
				second.Namespace = "other"
			}
			cleanup := second
			cleanup.Housekeeping = true
			sequence := []mutation{base, second, cleanup, cleanup}
			decisions := make([]bool, len(sequence))
			for i, m := range sequence {
				out, _ := applyMutation(context.Background(), d, m)
				if out != gateSimulated {
					t.Fatalf("not simulated: %v", out)
				}
				decisions[i] = d.DryRunLog.Recent(1)[0].Blocked == ""
			}
			if writes != 0 || d.Breaker.IsTripped("default", "api") || d.BlastRadius.AffectedNamespaces() != 0 {
				t.Fatal("preview changed live state")
			}
			if decisions[1] || !decisions[2] || decisions[3] {
				t.Fatalf("incorrect preview %v", decisions)
			}
			d.Policy().Mode = policy.Fix
			for i, m := range sequence {
				out, msg := applyMutation(context.Background(), d, m)
				if (out == gateApplied) != decisions[i] {
					t.Errorf("step %d differed from %v: %s", i, decisions, msg)
				}
			}
			if d.DryRunLog.session != nil {
				t.Fatal("simulation survived live dispatch")
			}
		})
	}
}

func TestSimulationSharedPolicy(t *testing.T) {
	kc := budgetClient()
	d, m := cappedAgent(t, kc)
	d.Policy().Mode = policy.DryRun
	d.DryRunLog = NewDryRunLog(1)
	now := testNow
	d.Now = func() time.Time { return now }
	simulate := func(want bool) {
		t.Helper()
		_, msg := applyMutation(context.Background(), d, m)
		if strings.Contains(msg, "blocked") == want {
			t.Fatalf("want allowed=%t: %s", want, msg)
		}
	}
	simulate(true)
	now = now.Add(time.Hour - time.Nanosecond)
	simulate(false)
	now = now.Add(time.Nanosecond)
	simulate(true)
	for _, a := range kc.Actions() {
		if a.GetVerb() != "get" {
			t.Fatal("preview wrote to API", a)
		}
	}
	pol := effectivePolicy(d, m.Namespace, m.Labels)
	now = now.Add(time.Minute)
	if why := checkBudget(context.Background(), d, pol, true); why != "" {
		t.Fatal(why)
	}
	now = now.Add(time.Hour - time.Minute)
	simulate(false)
	now = now.Add(time.Minute)
	simulate(true)
}

func TestSimulationConcurrentReservations(t *testing.T) {
	kc := budgetClient()
	d, m := cappedAgent(t, kc)
	d.Policy().Mode = policy.DryRun
	d.DryRunLog = NewDryRunLog(10)
	results := make(chan string, 10)
	for range cap(results) {
		go func() { _, msg := applyMutation(context.Background(), d, m); results <- msg }()
	}
	allowed := 0
	for range cap(results) {
		if !strings.Contains(<-results, "blocked") {
			allowed++
		}
	}
	if allowed != 1 || d.Limiter.Count() != 0 {
		t.Fatalf("allowed %d", allowed)
	}
}

package kube

import (
	"context"
	"maps"
	"sync"
	"time"
)

// A preview session has its own local windows. Serializing decisions here
// never holds the dashboard log lock while waiting on the API server.
type simulation struct {
	mu     sync.Mutex
	limits Deps
}

func (log *DryRunLog) resetSimulation() {
	if log == nil {
		return
	}
	log.mu.Lock()
	log.session = nil
	log.mu.Unlock()
}

func (log *DryRunLog) simulationFor(d *Deps) *simulation {
	log.mu.Lock()
	defer log.mu.Unlock()
	if log.session != nil {
		return log.session
	}
	local := Deps{}
	if d.Limiter != nil {
		local.Limiter = d.Limiter.Snapshot()
	}
	if d.HousekeepingLimiter != nil {
		local.HousekeepingLimiter = d.HousekeepingLimiter.Snapshot()
	}
	if d.Breaker != nil {
		local.Breaker = d.Breaker.Snapshot()
	}
	if b := d.BlastRadius; b != nil {
		b.mu.Lock()
		local.BlastRadius = &BlastRadiusTracker{now: b.now, namespaceCounts: maps.Clone(b.namespaceCounts), window: b.window, maxNamespaces: b.maxNamespaces, lastReset: b.lastReset}
		b.mu.Unlock()
	}
	if b := d.PolicyBudget; b != nil {
		local.PolicyBudget = &PolicyBudget{client: b.client, ns: b.ns, preview: map[string][]int64{}}
	}
	log.session = &simulation{limits: local}
	return log.session
}

func (s *simulation) decide(ctx context.Context, d *Deps, m mutation) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	local := &s.limits
	local.CRDStore, local.QuietHours, local.Now = d.CRDStore, d.QuietHours, d.Now
	matched, why := checkGuardrails(ctx, local, m)
	if why != "" {
		return why
	}
	if !allowAttempt(local, m) {
		return "rate limited"
	}
	return checkBudget(ctx, local, matched, false)
}

// Add only simulated attempts from this process. Every decision also reads
// live reservations, so attempts by other agents reduce available capacity.
func previewCount(hits map[string][]int64, key string, now time.Time) int {
	cutoff := now.Add(-time.Hour).UnixNano()
	for k, times := range hits {
		live := times[:0]
		for _, ts := range times {
			if ts > cutoff {
				live = append(live, ts)
			}
		}
		if len(live) == 0 {
			delete(hits, k)
		} else {
			hits[k] = live
		}
	}
	return len(hits[key])
}

package kube

import (
	"context"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
	eventsvc "github.com/supersaiyane/auto-agent-k8s/internal/events"
)

// checkGuardrails returns the policy selected after initial sync or a refusal.
func checkGuardrails(ctx context.Context, deps *Deps, m mutation) (*crd.Policy, string) {
	ns, wl := m.Namespace, m.Workload
	if ctx.Err() != nil {
		return nil, "operation cancelled"
	}
	if !deps.CRDStore.Ready() {
		return nil, "waiting for initial remediation policies"
	}
	// Quiet hours
	if deps.QuietHours != nil && deps.QuietHours.IsQuiet() {
		return nil, "quiet hours active: actions suppressed"
	}

	// Blast radius (housekeeping has its own budget, ISS-025)
	if !m.Housekeeping && deps.BlastRadius != nil && !deps.BlastRadius.AllowAction(ns) {
		return nil, "blast radius limit: too many namespaces affected this hour"
	}

	// CRD per-policy limits (ISS-037)
	matched := effectivePolicy(deps, ns, m.Labels)
	if why := staticRefusal(matched, m.ActionType); why != "" {
		return nil, why
	}

	// Circuit breaker
	if !m.Housekeeping && deps.Breaker != nil && !deps.Breaker.RecordAndCheck(ns, wl) {
		if deps.AlertManager != nil {
			deps.AlertManager.FireCircuitBreaker(ctx, ns, wl)
		}
		return nil, "circuit breaker tripped: too many actions on this workload"
	}

	return matched, ""
}

// auditAction records an action to the persistent audit log.
func auditAction(deps *Deps, action, ns, wl, pod, reason, result, detail string) {
	if deps.AuditLog != nil {
		deps.AuditLog.RecordAction(action, ns, wl, pod, reason, result, detail, string(deps.Policy().Mode))
	}
	// The same decision as an event, so it reaches the controller and the
	// dashboard from node agents too (ISS-061).
	sev := eventsvc.SevInfo
	switch result {
	case "blocked":
		sev = eventsvc.SevWarning
	case "failed":
		sev = eventsvc.SevCritical
	}
	recordEvent(deps, eventsvc.Event{Type: eventsvc.Audit, Severity: sev, Namespace: ns, Workload: wl, Pod: pod,
		Node: deps.NodeName, Reason: reason, Action: action, Result: result, Message: detail})
}

package kube

import (
	"fmt"
	"time"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
)

// effectivePolicy resolves CRD per-policy overrides for a given namespace + labels.
// Returns the first matching policy or nil if none match.
func effectivePolicy(deps *Deps, ns string, labels map[string]string) *crd.Policy {
	if labels == nil {
		return nil
	}
	policies := deps.CRDStore.Match(ns, labels)
	if len(policies) == 0 {
		return nil
	}
	return &policies[0]
}

// effectiveCooldown returns the per-policy cooldown or the global fallback.
func effectiveCooldown(pol *crd.Policy, globalUp, globalDown string) (up, down time.Duration) {
	up = parseDuration(globalUp, "2m")
	down = parseDuration(globalDown, "10m")
	if pol != nil && pol.Cooldown != "" {
		cd := parseDuration(pol.Cooldown, "")
		if cd > 0 {
			up = cd
			down = cd
		}
	}
	return
}

func staticRefusal(pol *crd.Policy, actionType string) string {
	if pol == nil {
		return ""
	}
	if pol.RequireApproval {
		return "CRD policy requires manual approval"
	}
	if actionType == "delete_pod" && pol.RestartStuckPods != nil && !*pol.RestartStuckPods {
		return fmt.Sprintf("CRD policy %s turns off pod restarts (actions.restartStuckPods: false)", pol.Name)
	}
	return ""
}

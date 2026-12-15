package ratelimit

import (
	"maps"
	"slices"
)

// Snapshot copies the live window for independent dry-run decisions.
func (l *ActionLimiter) Snapshot() *ActionLimiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	return &ActionLimiter{now: l.now, max: l.max, window: l.window, events: slices.Clone(l.events)}
}

// Snapshot includes prior attempts and trips without sharing mutable state.
func (cb *CircuitBreaker) Snapshot() *CircuitBreaker {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	actions := maps.Clone(cb.actions)
	for key, v := range actions {
		actions[key] = slices.Clone(v)
	}
	return &CircuitBreaker{now: cb.now, threshold: cb.threshold, window: cb.window, actions: actions, tripped: maps.Clone(cb.tripped)}
}

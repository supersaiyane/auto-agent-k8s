package ratelimit

import (
	"testing"
	"time"
)

func TestIndependentSnapshot(t *testing.T) {
	l := NewActionLimiter(2, time.Hour)
	if !l.Allow() {
		t.Fatal("setup")
	}
	copy := l.Snapshot()
	if !copy.Allow() || copy.Allow() || l.Count() != 1 {
		t.Fatal("rate window not isolated")
	}
	b := NewCircuitBreaker(2, time.Hour)
	if !b.RecordAndCheck("ns", "api") {
		t.Fatal("setup")
	}
	cloned := b.Snapshot()
	if cloned.RecordAndCheck("ns", "api") || b.IsTripped("ns", "api") || !cloned.Snapshot().IsTripped("ns", "api") {
		t.Fatal("breaker not isolated")
	}
}

package kube

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kt "k8s.io/client-go/testing"

	eventsvc "github.com/supersaiyane/auto-agent-k8s/internal/events"
)

// TEST-01: cancel the old controller's context while the API handles its
// patch. Inspect the durable queue at that instant, before recording a result.
func TestApprovalLossDuringDispatch(t *testing.T) {
	h := storedHarness(t, testHPA())
	id := queuedFix(t, h, hpaFinding(h.deps).Proposal)
	old, cancel := context.WithCancel(context.Background())
	defer cancel()
	kc := fakeOf(h)
	writes := 0
	kc.PrependReactor("patch", "horizontalpodautoscalers", func(kt.Action) (bool, runtime.Object, error) {
		writes++
		cancel()
		// A separate client reads the same persisted claim. Avoid re-entering
		// the fake client's action mutex from inside the reactor.
		claim, err := kc.Tracker().Get(corev1.SchemeGroupVersion.WithResource("configmaps"), agentNS, ApprovalsConfigMap)
		if err != nil {
			t.Fatal(err)
		}
		next := storedHarness(t, testHPA(), claim)
		if v := onlyApproval(t, next.deps); v.State != approvalApproved || v.Result != "" {
			t.Fatalf("missing in-flight claim: %+v", v)
		}
		if _, err := ApproveFix(context.Background(), next.deps, id, approver); !errors.Is(err, ErrApprovalDecided) || maxReplicas(t, next) != 4 {
			t.Fatalf("duplicate during dispatch: %v", err)
		}
		return false, nil, nil
	})
	if _, err := ApproveFix(old, h.deps, id, approver); err != nil {
		t.Fatal(err)
	}
	restart(h)
	if v := onlyApproval(t, h.deps); v.Result != "applied" || maxReplicas(t, h) != 6 || writes != 1 {
		t.Fatalf("wrong final state: %+v, writes=%d", v, writes)
	}
	audits := 0
	for _, e := range h.rec.Recent(50) {
		if e.Type == eventsvc.Audit && e.Action == "raise_hpa_max" && e.Result == "success" {
			audits++
		}
	}
	if audits != 1 {
		t.Fatalf("successful audit count: %d", audits)
	}
	follow := *hpaFinding(h.deps).Proposal
	follow.Apply = func() error { t.Fatal("cancelled controller dispatched again"); return nil }
	if out, msg := applyMutation(old, h.deps, follow); out != gateBlocked || !strings.Contains(msg, "cancelled") {
		t.Fatalf("late dispatch: %v %s", out, msg)
	}
}

// TEST-03: distinguish an unavailable target read from a committed patch
// whose response was lost. A new proposal must revalidate its original limit.
func TestApprovalAPILoss(t *testing.T) {
	for _, phase := range []string{"before-dispatch", "lost-response"} {
		t.Run(phase, func(t *testing.T) {
			h := storedHarness(t, testHPA())
			ctx := context.Background()
			kc := fakeOf(h)
			id := queuedFix(t, h, hpaFinding(h.deps).Proposal)
			outage := true
			writes := 0
			kc.PrependReactor("get", "horizontalpodautoscalers", func(kt.Action) (bool, runtime.Object, error) {
				if outage && phase == "before-dispatch" {
					return true, nil, context.DeadlineExceeded
				}
				return false, nil, nil
			})
			kc.PrependReactor("patch", "horizontalpodautoscalers", func(a kt.Action) (bool, runtime.Object, error) {
				writes++
				if outage && phase == "lost-response" {
					handled, _, err := kt.ObjectReaction(kc.Tracker())(a)
					if err != nil || !handled {
						t.Fatalf("fake API did not apply the patch: %v", err)
					}
					return true, nil, context.DeadlineExceeded
				}
				return false, nil, nil
			})
			_, err := ApproveFix(ctx, h.deps, id, approver)
			outage = false
			restart(h)
			result := onlyApproval(t, h.deps).Result
			if phase == "before-dispatch" {
				if !errors.Is(err, ErrApprovalStale) || result != "blocked" || writes != 0 || maxReplicas(t, h) != 4 {
					t.Fatalf("unverified target: %v %s %d", err, result, writes)
				}
			} else if err != nil || result != "failed" || writes != 1 || maxReplicas(t, h) != 6 {
				t.Fatalf("ambiguous result: %v %s %d", err, result, writes)
			}
			if _, err := ApproveFix(ctx, h.deps, id, approver); !errors.Is(err, ErrApprovalDecided) {
				t.Fatalf("replayed request: %v", err)
			}
			fresh := queuedFix(t, h, hpaFinding(h.deps).Proposal)
			_, err = ApproveFix(ctx, h.deps, fresh, approver)
			if phase == "lost-response" && !errors.Is(err, ErrApprovalStale) {
				t.Fatalf("did not re-read target: %v", err)
			}
			if phase == "before-dispatch" && err != nil {
				t.Fatal(err)
			}
			if writes != 1 || maxReplicas(t, h) != 6 {
				t.Fatalf("unexpected write count after recovery: %d", writes)
			}
		})
	}
}

func TestExpiredTermLeavesApprovalPending(t *testing.T) {
	h := storedHarness(t, testHPA())
	id := queuedFix(t, h, hpaFinding(h.deps).Proposal)
	term, stop := context.WithCancel(t.Context())
	stop()
	if _, err := ApproveFix(term, h.deps, id, approver); !errors.Is(err, context.Canceled) {
		t.Fatalf("expired term: %v", err)
	}
	restart(h)
	if v := onlyApproval(t, h.deps); v.State != approvalPending || maxReplicas(t, h) != 4 {
		t.Fatalf("lost pending approval: %+v", v)
	}
	if _, err := ApproveFix(t.Context(), h.deps, id, approver); err != nil || maxReplicas(t, h) != 6 {
		t.Fatalf("successor: %v", err)
	}
}

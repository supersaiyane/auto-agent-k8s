package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
)

const budgetConfigMap = "auto-agent-budgets"
const budgetKey = "reservations.json"

// PolicyBudget shares a rolling hour of attempted actions across an installation.
type PolicyBudget struct {
	client  kubernetes.Interface
	ns      string
	preview map[string][]int64 // set only on the simulation copy, under its lock
}

// NewPolicyBudget uses the chart-provisioned ConfigMap in the agent namespace.
func NewPolicyBudget(client kubernetes.Interface, ns string) *PolicyBudget {
	if client == nil || ns == "" {
		return nil
	}
	return &PolicyBudget{client: client, ns: ns}
}

func checkBudget(ctx context.Context, deps *Deps, pol *crd.Policy, reserve bool) string {
	if pol == nil || pol.MaxActionsPerHour <= 0 {
		return ""
	}
	b := deps.PolicyBudget
	if b == nil {
		return fmt.Sprintf("CRD policy %s sets maxActionsPerHour but no budget tracker is configured", pol.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		return b.check(ctx, pol, deps.clock(), reserve)
	})
	if err != nil {
		return fmt.Sprintf("CRD policy %s: %v", pol.Name, err)
	}
	return ""
}

// A conflict invalidates the entire decision. Retry from a fresh snapshot.
func (b *PolicyBudget) check(ctx context.Context, p *crd.Policy, now time.Time, reserve bool) error {
	cm, err := b.client.CoreV1().ConfigMaps(b.ns).Get(ctx, budgetConfigMap, metav1.GetOptions{})
	if err != nil {
		countAPIError(err, "configmaps", b.ns)
		return errors.New("cannot read policy budget")
	}
	if cm.ResourceVersion == "" {
		return errors.New("missing budget resource version")
	}
	hits := map[string][]int64{}
	if raw, ok := cm.Data[budgetKey]; ok {
		if json.Unmarshal([]byte(raw), &hits) != nil || hits == nil {
			return errors.New("invalid policy budget")
		}
	}
	cutoff := now.Add(-time.Hour).UnixNano()
	for key, times := range hits {
		live := times[:0]
		for _, ts := range times {
			if ts <= 0 {
				return errors.New("invalid reservation timestamp")
			}
			if ts > cutoff {
				live = append(live, ts)
			}
		}
		if len(live) == 0 {
			delete(hits, key)
		} else {
			hits[key] = live
		}
	}
	key := p.Namespace + "/" + p.Name
	used := len(hits[key])
	if !reserve {
		used += previewCount(b.preview, key, now)
	}
	if used >= p.MaxActionsPerHour {
		return fmt.Errorf("allows %d actions per hour, %d used", p.MaxActionsPerHour, used)
	}
	if !reserve {
		if b.preview != nil {
			b.preview[key] = append(b.preview[key], now.UnixNano())
		}
		return nil
	}
	hits[key] = append(hits[key], now.UnixNano())
	raw, err := json.Marshal(hits)
	if err != nil || len(raw) > maxStoredBytes {
		return errors.New("cannot encode policy budget within storage limit")
	}
	patch := mergePatch(map[string]any{"metadata": map[string]string{"resourceVersion": cm.ResourceVersion}, "data": map[string]string{budgetKey: string(raw)}})
	return writeAgentSetting(budgetConfigMap, func() error {
		_, err := b.client.CoreV1().ConfigMaps(b.ns).Patch(ctx, budgetConfigMap, types.MergePatchType, patch, metav1.PatchOptions{})
		if err != nil {
			countAPIError(err, "configmaps", b.ns)
			if !apierrors.IsConflict(err) {
				return errors.New("cannot reserve policy budget")
			}
		}
		return err
	})
}

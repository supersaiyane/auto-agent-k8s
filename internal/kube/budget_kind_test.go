//go:build kindbudget

package kube

import (
	"context"
	"os"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
)

// TestKindBudget uses only the private kubeconfig from the disposable Helm run.
// Both service accounts must be able to reserve. No workload is modified.
func TestKindBudget(t *testing.T) {
	path, ns := os.Getenv("E2E_BUDGET_CONFIG"), os.Getenv("E2E_BUDGET_NS")
	if path == "" || ns == "" {
		t.Fatal("run through make e2e")
	}
	agent := func(account string) *Deps {
		cfg, err := clientcmd.BuildConfigFromFlags("", path)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Impersonate.UserName = "system:serviceaccount:" + ns + ":" + account
		client, err := kubernetes.NewForConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return &Deps{PolicyBudget: NewPolicyBudget(client, ns)}
	}
	controller, node := agent("auto-agent"), agent("auto-agent-node")
	ctx := context.Background()
	pol := &crd.Policy{Namespace: ns, Name: "e2e-budget", MaxActionsPerHour: 1}
	for role, d := range map[string]*Deps{"controller": controller, "node": node} {
		own := *pol
		own.Name += "-" + role
		if why := checkBudget(ctx, d, &own, true); why != "" {
			t.Fatal(why)
		}
	}
	results := make(chan string, 2)
	start := make(chan struct{})
	for _, d := range []*Deps{controller, node} {
		go func() { <-start; results <- checkBudget(ctx, d, pol, true) }()
	}
	close(start)
	first, second := <-results, <-results
	if first != "" {
		first, second = second, first
	}
	if first != "" || !strings.Contains(second, "1 used") {
		t.Fatalf("expected one winner, got %q and %q", first, second)
	}
	if why := checkBudget(ctx, agent("auto-agent"), pol, true); !strings.Contains(why, "1 used") {
		t.Fatalf("new client lost reservation: %q", why)
	}
}

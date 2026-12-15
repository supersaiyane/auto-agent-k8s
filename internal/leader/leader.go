package leader

import (
	"context"
	"os"
	"sync"
	"sync/atomic"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
	"k8s.io/klog/v2"
)

type Elector struct {
	mu      sync.Mutex
	term    context.Context
	current atomic.Value // string: the identity holding the lease
}

// Term returns the current lease context, or nil on a standby.
// client-go cancels this context when renewal stops.
func (e *Elector) Term() context.Context {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.term == nil || e.term.Err() != nil {
		return nil
	}
	return e.term
}

func (e *Elector) IsLeader() bool { return e.Term() != nil }

// Leader is the identity (pod name) of the current leader, or "" before
// one is known. A standby controller proxies to it (ADR-001).
func (e *Elector) Leader() string {
	id, _ := e.current.Load().(string) // unset before the first leader is seen
	return id
}

func Start(ctx context.Context, kc kubernetes.Interface, namespace, name, identity string) *Elector {
	e := &Elector{}

	// Each pod must have a unique identity for leader election.
	// The caller passes POD_NAME (downward API); fall back to the hostname.
	if identity == "" {
		var err error
		identity, err = os.Hostname()
		if err != nil {
			klog.Fatalf("cannot determine leader identity: %v", err)
		}
	}
	klog.Infof("leader election identity: %s", identity)

	lock, err := resourcelock.New(
		resourcelock.LeasesResourceLock,
		namespace,
		name,
		kc.CoreV1(),
		kc.CoordinationV1(),
		resourcelock.ResourceLockConfig{Identity: identity},
	)
	if err != nil {
		klog.Fatalf("failed to create leader lock: %v", err)
	}

	cfg := leaderelection.LeaderElectionConfig{
		Lock:            lock,
		ReleaseOnCancel: true,
		LeaseDuration:   15e9, // 15s
		RenewDeadline:   10e9, // 10s
		RetryPeriod:     2e9,  // 2s
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: func(term context.Context) {
				e.mu.Lock()
				defer e.mu.Unlock()
				// A delayed callback from an old election must not replace a new term.
				if term.Err() != nil {
					return
				}
				klog.Infof("acquired leader lease")
				e.term = term
			},
			OnStoppedLeading: func() {
				klog.Infof("lost leader lease")
				e.mu.Lock()
				e.term = nil
				e.mu.Unlock()
			},
			OnNewLeader: func(identity string) {
				klog.Infof("current leader: %s", identity)
				e.current.Store(identity)
			},
		},
	}
	go func() {
		for ctx.Err() == nil {
			leaderelection.RunOrDie(ctx, cfg)
		}
	}()
	return e
}

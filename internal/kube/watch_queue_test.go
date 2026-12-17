package kube

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"github.com/supersaiyane/auto-agent-k8s/internal/obs"
)

type blockedCache struct {
	cache.Store
	entered, release chan struct{}
}

func (c *blockedCache) GetByKey(key string) (any, bool, error) {
	if key == "default/hold" {
		close(c.entered)
		<-c.release
	}
	return c.Store.GetByKey(key)
}

func TestWatcherOverflowReconcilesLatestOnce(t *testing.T) {
	pods := &blockedCache{cache.NewStore(cache.MetaNamespaceKeyFunc), make(chan struct{}), make(chan struct{})}
	crash := dispatchPod(time.Hour, corev1.ContainerStatus{State: waiting("CrashLoopBackOff", "")})
	recovered := crash.DeepCopy()
	recovered.Name = "recovered"
	recovered.OwnerReferences = nil
	for _, p := range []*corev1.Pod{crash, recovered} {
		if err := pods.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	h := dispatchHarness(t, crash)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q := newWatchQueue(pods, cache.NewStore(cache.MetaNamespaceKeyFunc), 1)
	overflow, retries := testutil.ToFloat64(obs.WatcherOverflowTotal), testutil.ToFloat64(obs.WatcherRetriesTotal)
	q.start(ctx, h.deps, 1)
	q.enqueuePod("default/hold")
	select {
	case <-pods.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	q.enqueuePod("default/recovered")
	for range 25 {
		q.enqueuePod("default/" + crash.Name)
	}
	healthy := recovered.DeepCopy()
	healthy.Status.ContainerStatuses = nil
	if err := pods.Update(healthy); err != nil {
		t.Fatal(err)
	}
	close(pods.release)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && (len(recordedIncidents(h)) == 0 || testutil.ToFloat64(obs.WatcherRetriesTotal)-retries < 2) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if !h.deps.WaitIdle(3 * time.Second) {
		t.Fatal("workers did not stop")
	}
	if testutil.ToFloat64(obs.WatcherOverflowTotal)-overflow != 25 || testutil.ToFloat64(obs.WatcherRetriesTotal)-retries < 2 {
		t.Fatal("overflow or retry counter missing")
	}
	if events := recordedIncidents(h); len(events) != 1 || events[0].Pod != crash.Name {
		t.Fatalf("expected one current incident: %+v", events)
	}
	deletes := 0
	for _, a := range fakeOf(h).Actions() {
		if a.GetVerb() == "delete" {
			deletes++
		}
	}
	if deletes != 1 {
		t.Fatalf("expected one repair, got %d", deletes)
	}
}

func TestWatcherCancellationDuringOverflow(t *testing.T) {
	pods := cache.NewStore(cache.MetaNamespaceKeyFunc)
	if err := pods.Add(dispatchPod(time.Hour, corev1.ContainerStatus{})); err != nil {
		t.Fatal(err)
	}
	q := newWatchQueue(pods, nil, 1)
	q.enqueuePod("default/a")
	q.enqueuePod("default/b")
	ctx, cancel := context.WithCancel(context.Background())
	d := &Deps{}
	q.start(ctx, d, 0)
	cancel()
	if !d.WaitIdle(time.Second) {
		t.Fatal("shutdown stalled on full queue")
	}
}

// This is an in-process backlog test, not a cluster capacity benchmark.
type timedPodStore struct {
	cache.Store
	mu       sync.Mutex
	first    map[string]time.Duration
	start    time.Time
	complete chan struct{}
	target   int
}

func (s *timedPodStore) GetByKey(key string) (any, bool, error) {
	obj, exists, err := s.Store.GetByKey(key)
	if exists && err == nil {
		s.mu.Lock()
		if _, seen := s.first[key]; !seen {
			s.first[key] = time.Since(s.start)
			if len(s.first) == s.target {
				close(s.complete)
			}
		}
		s.mu.Unlock()
	}
	return obj, exists, err
}

func TestWatcherBurst(t *testing.T) {
	const total = 1000
	const limit = maxConcurrentHandlers * 10
	pods := &timedPodStore{Store: cache.NewStore(cache.MetaNamespaceKeyFunc), first: make(map[string]time.Duration), complete: make(chan struct{}), target: total}
	for i := range total {
		p := dispatchPod(time.Hour, corev1.ContainerStatus{State: runningSince(time.Hour), Ready: true})
		p.Name = fmt.Sprintf("healthy-%d", i)
		if err := pods.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	h := newFindingHarness(t)
	q := newWatchQueue(pods, nil, limit)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pods.start = time.Now()
	for _, key := range pods.ListKeys() {
		q.enqueuePod(key)
	}
	if q.keys.Len() != limit {
		t.Fatalf("unexpected backlog %d", q.keys.Len())
	}
	q.start(ctx, h.deps, maxConcurrentHandlers)
	select {
	case <-pods.complete:
	case <-ctx.Done():
		t.Fatal("failed to revisit every key before timeout")
	}
	cancel()
	if !h.deps.WaitIdle(3 * time.Second) {
		t.Fatal("worker shutdown timed out")
	}
	delays := make([]time.Duration, 0, total)
	for _, duration := range pods.first {
		delays = append(delays, duration)
	}
	slices.Sort(delays)
	t.Logf("synthetic healthy pod burst, keys=%d workers=%d admission=%d p95=%v max=%v", len(delays), maxConcurrentHandlers, limit, delays[total*95/100-1], delays[total-1])
}

func TestWatcherQueueDelay(t *testing.T) {
	now := time.Unix(0, 0)
	var waits []float64
	fifo := newTimedFIFO(func() time.Time { return now }, func(seconds float64) { waits = append(waits, seconds) })
	q := workqueue.NewTypedWithConfig(workqueue.TypedQueueConfig[string]{Queue: fifo})
	defer q.ShutDown()
	q.Add("a")
	now = now.Add(time.Second)
	q.Add("a")
	q.Add("b")
	now = now.Add(time.Second)
	first, _ := q.Get()
	q.Add(first)
	q.Done(first)
	now = now.Add(time.Second)
	second, _ := q.Get()
	q.Done(second)
	last, _ := q.Get()
	q.Done(last)
	if first != "a" || second != "b" || last != "a" || !slices.Equal(waits, []float64{2, 2, 1}) || len(fifo.entered) != 0 {
		t.Fatalf("unexpected dequeue order, duration or retained timestamps: %s %s %s %v", first, second, last, waits)
	}
}

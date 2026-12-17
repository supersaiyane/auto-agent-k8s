package kube

import (
	"context"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"

	"github.com/supersaiyane/auto-agent-k8s/internal/obs"
)

// Queue keys, never captured event payloads. Repeated updates coalesce and
// workqueue serializes each key, including a change during processing.
// Namespaced keys are pods. The single local node always gets admission.
type watchQueue struct {
	keys        workqueue.TypedInterface[string]
	pods, nodes cache.Store
	limit       int
	rescan      chan struct{}
	space       chan struct{}
}

// Client-go serializes FIFO access under its queue lock. A duplicate Touch
// keeps the original timestamp. Requeue after Done starts a fresh interval.
type timedFIFO struct {
	workqueue.Queue[string]
	entered map[string]time.Time
	now     func() time.Time
	observe func(float64)
}

func newTimedFIFO(now func() time.Time, observe func(float64)) *timedFIFO {
	return &timedFIFO{Queue: workqueue.DefaultQueue[string](), entered: make(map[string]time.Time), now: now, observe: observe}
}

func (f *timedFIFO) Push(key string) {
	f.entered[key] = f.now()
	f.Queue.Push(key)
}

func (f *timedFIFO) Pop() string {
	key := f.Queue.Pop()
	elapsed := f.now().Sub(f.entered[key])
	delete(f.entered, key)
	f.observe(elapsed.Seconds())
	return key
}

func newWatchQueue(pods, nodes cache.Store, limit int) *watchQueue {
	keys := workqueue.NewTypedWithConfig(workqueue.TypedQueueConfig[string]{
		Queue: newTimedFIFO(time.Now, obs.WatcherQueueSeconds.Observe),
	})
	return &watchQueue{keys: keys, pods: pods, nodes: nodes, limit: limit, rescan: make(chan struct{}, 1), space: make(chan struct{}, 1)}
}

func (q *watchQueue) enqueuePod(key string) {
	if q.keys.Len() < q.limit {
		q.keys.Add(key)
		return
	}
	obs.WatcherOverflowTotal.Inc()
	select {
	case q.rescan <- struct{}{}:
	default:
	}
}

// Keep at most one pending rescan. A single producer waits for capacity
// outside the informer callback. Further overflows schedule another pass.
func (q *watchQueue) retry(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.rescan:
			for _, key := range q.pods.ListKeys() {
				for q.keys.Len() >= q.limit {
					select {
					case <-ctx.Done():
						return
					case <-q.space:
					}
				}
				if ctx.Err() != nil {
					return
				}
				obs.WatcherRetriesTotal.Inc()
				q.keys.Add(key)
			}
		}
	}
}

func (q *watchQueue) start(ctx context.Context, d *Deps, workers int) {
	d.inflight = &sync.WaitGroup{}
	d.inflight.Add(workers + 1)
	context.AfterFunc(ctx, q.keys.ShutDown)
	go func() { defer d.inflight.Done(); q.retry(ctx) }()
	for range workers {
		go func() {
			defer d.inflight.Done()
			for ctx.Err() == nil {
				key, stop := q.keys.Get()
				if stop {
					return
				}
				select {
				case q.space <- struct{}{}:
				default:
				}
				if ctx.Err() == nil {
					q.reconcile(ctx, d, key)
				}
				q.keys.Done(key)
			}
		}()
	}
}

func (q *watchQueue) reconcile(parent context.Context, d *Deps, key string) {
	store := q.nodes
	if strings.Contains(key, "/") {
		store = q.pods
	}
	obj, exists, err := store.GetByKey(key)
	if err != nil {
		obs.HandlerErrorsTotal.WithLabelValues("watcher", "cache").Inc()
		klog.Warningf("watcher cache read: %v", err)
		return
	}
	if !exists {
		return
	}
	ctx, cancel := context.WithTimeout(parent, handlerTimeout)
	defer cancel()
	switch current := obj.(type) {
	case *corev1.Pod:
		if current.DeletionTimestamp == nil && (d.NodeName == "" || current.Spec.NodeName == d.NodeName) {
			handlePodUpdate(ctx, d, current, current)
		}
	case *corev1.Node:
		if current.DeletionTimestamp == nil {
			handleNodePressure(ctx, d, current, current)
		}
	}
}

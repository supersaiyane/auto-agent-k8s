package kube

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"

	"github.com/supersaiyane/auto-agent-k8s/internal/obs"
)

const (
	informerResyncPeriod  = 5 * time.Minute
	maxConcurrentHandlers = 20
	handlerTimeout        = 60 * time.Second

	notReadyAfter = 3 * time.Minute // a running container not ready this long is NotReady
	pendingAfter  = 5 * time.Minute // a scheduled pod Pending this long is reported
)

// StartWatchers initializes pod and node informers with event handlers.
func StartWatchers(ctx context.Context, deps *Deps) {
	// Pod informer: filter to local node only (NODE_NAME set via downward API)
	nodeName := deps.NodeName
	var factory informers.SharedInformerFactory
	if nodeName != "" {
		klog.Infof("watcher: filtering pod informer to node %s", nodeName)
		factory = informers.NewSharedInformerFactoryWithOptions(
			deps.Client, informerResyncPeriod,
			informers.WithTweakListOptions(func(opts *metav1.ListOptions) {
				opts.FieldSelector = "spec.nodeName=" + nodeName
			}),
		)
	} else {
		klog.Warningf("watcher: NODE_NAME not set, watching all pods cluster-wide (not recommended)")
		factory = informers.NewSharedInformerFactory(deps.Client, informerResyncPeriod)
	}

	podInf := factory.Core().V1().Pods().Informer()
	// Node informer: only this agent's own node, since node actions are taken
	// only by the agent on that node (ISS-004).
	if deps.NodeName == "" {
		klog.Warningf("watcher: NODE_NAME not set, node pressure actions are disabled")
	}
	nodeFactory := informers.NewSharedInformerFactoryWithOptions(
		deps.Client, informerResyncPeriod,
		informers.WithTweakListOptions(func(opts *metav1.ListOptions) {
			opts.FieldSelector = "metadata.name=" + deps.NodeName
		}),
	)
	nodeInf := nodeFactory.Core().V1().Nodes().Informer()
	queue := newWatchQueue(podInf.GetStore(), nodeInf.GetStore(), maxConcurrentHandlers*10)
	if _, err := podInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		UpdateFunc: func(_, newObj interface{}) {
			if p, ok := newObj.(*corev1.Pod); ok {
				queue.enqueuePod(p.Namespace + "/" + p.Name)
			}
		},
	}); err != nil {
		obs.HandlerErrorsTotal.WithLabelValues("watcher", "register_pods").Inc()
		klog.Errorf("watcher: cannot register pod handler: %v", err)
		return
	}
	if _, err := nodeInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		UpdateFunc: func(oldObj, newObj interface{}) {
			oldNode, okOld := oldObj.(*corev1.Node)
			newNode, okNew := newObj.(*corev1.Node)
			if !okOld || !okNew {
				return
			}
			if pressureChanged(oldNode, newNode) {
				queue.keys.Add(newNode.Name)
			}
		},
	}); err != nil {
		obs.HandlerErrorsTotal.WithLabelValues("watcher", "register_nodes").Inc()
		klog.Errorf("watcher: cannot register node handler: %v", err)
		return
	}
	queue.start(ctx, deps, maxConcurrentHandlers)
	factory.Start(ctx.Done())
	nodeFactory.Start(ctx.Done())
	factory.WaitForCacheSync(ctx.Done())
	nodeFactory.WaitForCacheSync(ctx.Done())
	klog.Infof("watcher: informers synced and running")
}

// handlePodUpdate dispatches pod status changes to appropriate handlers.
func handlePodUpdate(ctx context.Context, deps *Deps, oldPod, newPod *corev1.Pod) {
	if !deps.Policy().Watched(newPod.Namespace) {
		return
	}
	if hasAnnotation(newPod, deps.Policy().ExcludedAnnotation) {
		return
	}

	wl := ownerName(newPod) // workload-level dedup key

	// Init container failures
	for _, ics := range newPod.Status.InitContainerStatuses {
		if ics.State.Waiting != nil {
			r := ics.State.Waiting.Reason
			if r == "CrashLoopBackOff" || r == "Error" || r == "ImagePullBackOff" {
				key := dedupKey(newPod.Namespace, wl, "InitFailed-"+ics.Name)
				if !deps.Dedup.Check(key) {
					obs.DedupSkippedTotal.WithLabelValues("InitContainerFailed").Inc()
					return
				}
				handleInitContainerFailure(ctx, deps, newPod, ics.Name, r)
				return
			}
		}
	}

	for _, cs := range newPod.Status.ContainerStatuses {
		// CrashLoopBackOff
		if cs.State.Waiting != nil && cs.State.Waiting.Reason == "CrashLoopBackOff" {
			key := dedupKey(newPod.Namespace, wl, "CrashLoopBackOff")
			if !deps.Dedup.Check(key) {
				obs.DedupSkippedTotal.WithLabelValues("CrashLoopBackOff").Inc()
				return
			}
			handleCrashLoop(ctx, deps, newPod, cs.Name)
			return
		}

		// ImagePullBackOff / ErrImagePull
		if cs.State.Waiting != nil &&
			(cs.State.Waiting.Reason == "ImagePullBackOff" || cs.State.Waiting.Reason == "ErrImagePull") {
			key := dedupKey(newPod.Namespace, wl, "ImagePullBackOff")
			if !deps.Dedup.Check(key) {
				obs.DedupSkippedTotal.WithLabelValues("ImagePullBackOff").Inc()
				return
			}
			handleImagePullBackOff(ctx, deps, newPod, cs.Name)
			return
		}

		// OOMKilled
		if cs.LastTerminationState.Terminated != nil &&
			cs.LastTerminationState.Terminated.Reason == "OOMKilled" {
			key := dedupKey(newPod.Namespace, wl, "OOMKilled")
			if !deps.Dedup.Check(key) {
				obs.DedupSkippedTotal.WithLabelValues("OOMKilled").Inc()
				return
			}
			handleOOM(ctx, deps, newPod, cs.Name)
			return
		}

		// CreateContainerConfigError
		if cs.State.Waiting != nil && cs.State.Waiting.Reason == "CreateContainerConfigError" {
			key := dedupKey(newPod.Namespace, wl, "ConfigError")
			if !deps.Dedup.Check(key) {
				obs.DedupSkippedTotal.WithLabelValues("ConfigError").Inc()
				return
			}
			handleConfigError(ctx, deps, newPod, cs.Name, cs.State.Waiting.Message)
			return
		}

		// Restart storm (>5 restarts but not yet in CrashLoopBackOff)
		if cs.RestartCount >= 5 && (cs.State.Waiting == nil || cs.State.Waiting.Reason != "CrashLoopBackOff") {
			key := dedupKey(newPod.Namespace, wl, "RestartStorm")
			if !deps.Dedup.Check(key) {
				obs.DedupSkippedTotal.WithLabelValues("RestartStorm").Inc()
				return
			}
			handleRestartStorm(ctx, deps, newPod, cs.Name, cs.RestartCount)
			return
		}

		// Additional pod waiting reasons (RunContainerError, ContainerCannotRun, etc.)
		if cs.State.Waiting != nil && isAdditionalPodReason(cs.State.Waiting.Reason) {
			reason := cs.State.Waiting.Reason
			key := dedupKey(newPod.Namespace, wl, reason)
			if !deps.Dedup.Check(key) {
				obs.DedupSkippedTotal.WithLabelValues(reason).Inc()
				return
			}
			handleAdditionalPodIssue(ctx, deps, newPod, cs.Name, reason, cs.State.Waiting.Message)
			return
		}

		// NotReady (container running but not ready for extended period)
		if cs.State.Running != nil && !cs.Ready && cs.RestartCount == 0 {
			if cs.State.Running.StartedAt.Time.Before(deps.clock().Add(-notReadyAfter)) {
				key := dedupKey(newPod.Namespace, wl, "NotReady")
				if !deps.Dedup.Check(key) {
					obs.DedupSkippedTotal.WithLabelValues("NotReady").Inc()
					return
				}
				handleNotReady(ctx, deps, newPod, cs.Name)
				return
			}
		}
	}

	// Pending pod detection
	if newPod.Status.Phase == corev1.PodPending {
		if newPod.CreationTimestamp.Time.Before(deps.clock().Add(-pendingAfter)) {
			key := dedupKey(newPod.Namespace, wl, "Pending")
			if !deps.Dedup.Check(key) {
				obs.DedupSkippedTotal.WithLabelValues("Pending").Inc()
				return
			}
			handlePending(ctx, deps, newPod)
		}
	}
}

// pressureChanged returns true if node memory or disk pressure status changed.
func pressureChanged(oldNode, newNode *corev1.Node) bool {
	return conditionStatus(oldNode, corev1.NodeMemoryPressure) != conditionStatus(newNode, corev1.NodeMemoryPressure) ||
		conditionStatus(oldNode, corev1.NodeDiskPressure) != conditionStatus(newNode, corev1.NodeDiskPressure)
}

func conditionStatus(node *corev1.Node, condType corev1.NodeConditionType) corev1.ConditionStatus {
	for _, c := range node.Status.Conditions {
		if c.Type == condType {
			return c.Status
		}
	}
	return corev1.ConditionUnknown
}

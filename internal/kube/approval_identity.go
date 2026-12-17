package kube

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// ErrApprovalStale rejects a missing, changed or unverified target.
var ErrApprovalStale = errors.New("approval target changed or could not be verified, request a fresh proposal")

func sameIdentity(a, b *fixSpec) bool {
	if a == nil || b == nil {
		return a == b
	}
	left, right := *a, *b
	left.Job, right.Job = "", ""
	return reflect.DeepEqual(left, right)
}

// WorkloadUID is the template owner for a CPU change and the scale target
// for an HPA. The HPA itself is still the object receiving the patch.
func (s fixSpec) guard() map[string]string {
	uid := s.UID
	if s.Action == "raise_cpu_limit" {
		uid = s.WorkloadUID
	}
	return map[string]string{"uid": string(uid), "resourceVersion": s.writeVersion}
}

func readFailure(err error, kind, ns string) error {
	countAPIError(err, kind, ns)
	return fmt.Errorf("%w (%s)", ErrApprovalStale, kind)
}

func approvalWorkload(ctx context.Context, d *Deps, ns, target string) (metav1.Object, *corev1.PodTemplateSpec, error) {
	kind, name, _ := strings.Cut(target, "/")
	opts := metav1.GetOptions{}
	switch kind {
	case "deployment":
		o, err := d.Client.AppsV1().Deployments(ns).Get(ctx, name, opts)
		if err != nil {
			return nil, nil, readFailure(err, "deployments", ns)
		}
		return o, &o.Spec.Template, nil
	case "statefulset":
		o, err := d.Client.AppsV1().StatefulSets(ns).Get(ctx, name, opts)
		if err != nil {
			return nil, nil, readFailure(err, "statefulsets", ns)
		}
		return o, &o.Spec.Template, nil
	case "daemonset":
		o, err := d.Client.AppsV1().DaemonSets(ns).Get(ctx, name, opts)
		if err != nil {
			return nil, nil, readFailure(err, "daemonsets", ns)
		}
		return o, &o.Spec.Template, nil
	}
	return nil, nil, ErrApprovalStale
}

// Resolve indirect targets at queue time, never when decoding old records.
func bindWorkload(d *Deps, m *mutation) error {
	ctx, cancel := approvalCtx()
	defer cancel()
	obj, _, err := approvalWorkload(ctx, d, m.Namespace, m.Workload)
	if err != nil {
		return err
	}
	if obj.GetUID() == "" || obj.GetDeletionTimestamp() != nil {
		return ErrApprovalStale
	}
	s := *m.Fix
	s.WorkloadUID = obj.GetUID()
	if s.Action == "raise_cpu_limit" {
		s.Generation = obj.GetGeneration()
	}
	m.Fix = &s
	return nil
}

func liveObject(o metav1.Object, uid types.UID) bool {
	return uid != "" && o.GetUID() == uid && o.GetResourceVersion() != "" && o.GetDeletionTimestamp() == nil
}

// Rebuild only after the queue has durably consumed the approval. An old
// record with no identity cannot acquire one from a same-name replacement.
func refreshApproval(ctx context.Context, d *Deps, m mutation) (mutation, error) {
	if m.Fix == nil || m.Fix.UID == "" {
		return mutation{}, ErrApprovalStale
	}
	pol := d.Policy()
	if m.Namespace != "" && !pol.Fixable(m.Namespace) {
		return mutation{}, fmt.Errorf("%w: namespace outside the fix scope", ErrApprovalStale)
	}
	if !proposable(pol, m) {
		return mutation{}, ErrApprovalStale
	}
	ctx, cancel := context.WithTimeout(ctx, approvalApplyTimeout)
	defer cancel()
	s := *m.Fix
	labels, err := s.validate(ctx, d)
	if err != nil {
		return mutation{}, err
	}
	fresh, err := buildFix(d, s)
	if err != nil {
		return mutation{}, err
	}
	if labels == nil {
		labels = map[string]string{}
	}
	fresh.Labels = labels
	return *fresh, nil
}

func (s *fixSpec) validate(ctx context.Context, d *Deps) (map[string]string, error) {
	ns, name := s.Namespace, s.Name
	opts := metav1.GetOptions{}
	switch s.Action {
	case "raise_hpa_max":
		h, err := d.Client.AutoscalingV2().HorizontalPodAutoscalers(ns).Get(ctx, name, opts)
		if err != nil {
			return nil, readFailure(err, "horizontalpodautoscalers", ns)
		}
		ref := h.Spec.ScaleTargetRef
		c := hpaCondition(h, autoscalingv2.ScalingLimited)
		if !liveObject(h, s.UID) || h.Generation != s.Generation || h.Spec.MaxReplicas != s.From || s.To <= s.From || strings.ToLower(ref.Kind)+"/"+ref.Name != s.Target ||
			c == nil || c.Status != corev1.ConditionTrue || c.Reason != "TooManyReplicas" || d.clock().Sub(c.LastTransitionTime.Time) < hpaLimitedFor ||
			(h.Spec.MinReplicas != nil && *h.Spec.MinReplicas >= s.From) {
			return nil, ErrApprovalStale
		}
		obj, t, err := approvalWorkload(ctx, d, ns, s.Target)
		if err != nil {
			return nil, err
		}
		if !liveObject(obj, s.WorkloadUID) {
			return nil, ErrApprovalStale
		}
		labels := t.Labels
		if labels == nil {
			labels = map[string]string{}
		}
		pol := d.Policy()
		if s.To > pol.MaxReplicas || s.To > scaleLimitsFor(pol, effectivePolicy(d, ns, labels)).max {
			return nil, ErrApprovalStale
		}
		s.writeVersion = h.ResourceVersion
		return labels, nil
	case "resume_deployment":
		o, err := d.Client.AppsV1().Deployments(ns).Get(ctx, name, opts)
		if err != nil {
			return nil, readFailure(err, "deployments", ns)
		}
		if !liveObject(o, s.UID) || o.Generation != s.Generation || !o.Spec.Paused {
			return nil, ErrApprovalStale
		}
		s.writeVersion = o.ResourceVersion
		return o.Spec.Template.Labels, nil
	case "expand_pvc":
		o, err := d.Client.CoreV1().PersistentVolumeClaims(ns).Get(ctx, name, opts)
		if err != nil {
			return nil, readFailure(err, "persistentvolumeclaims", ns)
		}
		size, err := resource.ParseQuantity(s.Size)
		if err != nil || !liveObject(o, s.UID) || o.ResourceVersion != s.Version || size.Cmp(*o.Spec.Resources.Requests.Storage()) <= 0 || size.Cmp(*o.Status.Capacity.Storage()) <= 0 {
			return nil, ErrApprovalStale
		}
		if ok, _ := volumeExpandable(ctx, d, o); !ok {
			return nil, ErrApprovalStale
		}
		s.writeVersion = o.ResourceVersion
		return o.Labels, nil
	case "run_cronjob_now":
		o, err := d.Client.BatchV1().CronJobs(ns).Get(ctx, name, opts)
		if err != nil {
			return nil, readFailure(err, "cronjobs", ns)
		}
		if !liveObject(o, s.UID) || o.ResourceVersion != s.Version || (o.Spec.Suspend != nil && *o.Spec.Suspend) {
			return nil, ErrApprovalStale
		}
		return o.Spec.JobTemplate.Spec.Template.Labels, nil
	case "delete_stuck_pods":
		o, err := d.Client.AppsV1().DaemonSets(ns).Get(ctx, name, opts)
		if err != nil {
			return nil, readFailure(err, "daemonsets", ns)
		}
		if !liveObject(o, s.UID) || o.Generation != s.Generation || len(s.Pods) == 0 {
			return nil, ErrApprovalStale
		}
		s.podVersions = make(map[string]string)
		for _, pod := range s.Pods {
			p, err := d.Client.CoreV1().Pods(ns).Get(ctx, pod, opts)
			if err != nil {
				return nil, readFailure(err, "pods", ns)
			}
			since, ready := notReadyFor(p, d.clock())
			if !liveObject(p, s.PodUIDs[pod]) || !metav1.IsControlledBy(p, o) || ready || since < stuckFor {
				return nil, ErrApprovalStale
			}
			s.podVersions[pod] = p.ResourceVersion
		}
		return o.Spec.Template.Labels, nil
	case "raise_cpu_limit":
		return s.validateCPU(ctx, d)
	}
	return nil, ErrApprovalStale
}

func (s *fixSpec) validateCPU(ctx context.Context, d *Deps) (map[string]string, error) {
	ns := s.Namespace
	obj, t, err := approvalWorkload(ctx, d, ns, strings.ToLower(s.Kind)+"/"+s.Name)
	if err != nil {
		return nil, err
	}
	if !liveObject(obj, s.WorkloadUID) || obj.GetGeneration() != s.Generation {
		return nil, ErrApprovalStale
	}
	pod, err := d.Client.CoreV1().Pods(ns).Get(ctx, s.SourcePod, metav1.GetOptions{})
	if err != nil {
		return nil, readFailure(err, "pods", ns)
	}
	owner := metav1.GetControllerOf(pod)
	if !liveObject(pod, s.UID) || owner == nil {
		return nil, ErrApprovalStale
	}
	if s.Kind == "Deployment" {
		if owner.Kind != "ReplicaSet" {
			return nil, ErrApprovalStale
		}
		rs, err := d.Client.AppsV1().ReplicaSets(ns).Get(ctx, owner.Name, metav1.GetOptions{})
		if err != nil {
			return nil, readFailure(err, "replicasets", ns)
		}
		if !liveObject(rs, owner.UID) || !metav1.IsControlledBy(rs, obj) {
			return nil, ErrApprovalStale
		}
	} else if !metav1.IsControlledBy(pod, obj) {
		return nil, ErrApprovalStale
	}
	to, err := resource.ParseQuantity(s.CPU)
	c := containerSpec(&corev1.Pod{Spec: t.Spec}, s.Container)
	src := containerSpec(pod, s.Container)
	if err != nil || c == nil || src == nil || c.Resources.Limits.Cpu().IsZero() || c.Resources.Limits.Cpu().String() != s.FromCPU || src.Resources.Limits.Cpu().String() != s.FromCPU || to.Cmp(*c.Resources.Limits.Cpu()) <= 0 {
		return nil, ErrApprovalStale
	}
	s.writeVersion = obj.GetResourceVersion()
	return t.Labels, nil
}

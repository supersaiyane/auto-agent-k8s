package kube

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
)

// refreshHandoff uses existing list permission. Never replay a superseded edit.
func (r *Reloader) refreshHandoff(ctx context.Context, p *pendingChange) bool {
	if !r.deps.Policy().Watched(p.ns) {
		return false
	}
	list, err := r.deps.Client.CoreV1().ConfigMaps(p.ns).List(ctx, metav1.ListOptions{
		FieldSelector: fields.OneTermEqualSelector("metadata.name", p.ref.Name).String(),
	})
	if err != nil {
		countAPIError(err, "configmaps", p.ns)
		return false
	}
	for i := range list.Items {
		cm := &list.Items[i]
		if cm.Name == p.ref.Name && cm.ResourceVersion == p.version {
			p.data, p.objAnn = configMapData(cm), cm.Annotations
			return true
		}
	}
	return false
}

// Resume only a contiguous prefix of matching Deployments ending in a live
// rollout. A completed, reverted or unrecognized wave authorizes no writes.
func (r *Reloader) resumeDeployment(ctx context.Context, w *wave) bool {
	p := w.change
	key := reloadAnnotation(p.ref)
	for i, target := range w.todo {
		if target.Kind != "Deployment" {
			return false
		}
		d, err := r.deps.Client.AppsV1().Deployments(p.ns).Get(ctx, target.Name, metav1.GetOptions{})
		if err != nil || d.Spec.Template.Annotations[key+"-source"] != p.version {
			return false
		}
		use := templateRefs(&d.Spec.Template.Spec)[p.ref]
		if use == nil {
			return false
		}
		hash := usedHash(use, p.data)
		if d.Spec.Template.Annotations[key] != hash {
			return false
		}
		w.current, w.startedAt, w.hash = &target, p.dueAt, hash
		if d.Status.ObservedGeneration < d.Generation || isRolloutStuck(d) {
			return false
		}
		want := valueOr(d.Spec.Replicas, 1)
		if d.Status.Replicas != want || d.Status.UpdatedReplicas != want || d.Status.ReadyReplicas != want || d.Status.AvailableReplicas != want {
			w.todo = w.todo[i+1:]
			return true
		}
	}
	return false
}

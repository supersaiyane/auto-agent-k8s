package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kt "k8s.io/client-go/testing"

	"github.com/supersaiyane/auto-agent-k8s/internal/crd"
)

func TestApprovalIdentityReplacementAfterRestart(t *testing.T) {
	obj := testHPA()
	obj.UID = "original"
	obj.ResourceVersion = "1"
	h := storedHarness(t, obj)
	f := hpaFinding(h.deps)
	f.Proposal = proposeHPAMax(h.deps, obj, "deployment/web", 6)
	ctx := context.Background()
	report(ctx, h.deps, f)
	id := onlyApproval(t, h.deps).ID
	restart(h)
	client := h.deps.Client.AutoscalingV2().HorizontalPodAutoscalers("default")
	if err := client.Delete(ctx, "web", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	obj.UID = "replacement"
	obj.ResourceVersion = "2"
	if _, err := client.Create(ctx, obj, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	msg, err := ApproveFix(ctx, h.deps, id, approver)
	if !errors.Is(err, ErrApprovalStale) || maxReplicas(t, h) != 4 || onlyApproval(t, h.deps).Result != "blocked" {
		t.Fatalf("replacement was not protected: %s %v", msg, err)
	}
}

func queuedFix(t *testing.T, h *findingHarness, m *mutation) string {
	t.Helper()
	p, _, err := h.deps.Approvals.propose(h.deps, *m, "test", testNow)
	if err != nil {
		t.Fatal(err)
	}
	restart(h)
	return p.id
}

func TestApprovalCurrentPolicy(t *testing.T) {
	for _, change := range []string{"selector", "ceiling", "recovered", "max", "target", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			o := testHPA()
			h := storedHarness(t, o)
			id := queuedFix(t, h, hpaFinding(h.deps).Proposal)
			ds := h.deps.Client.AppsV1().Deployments("default")
			w, err := ds.Get(ctx, "web", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			w.Spec.Template.Labels = map[string]string{"app": "api"}
			switch change {
			case "selector", "ceiling":
				h.deps.CRDStore.Update("default", []crd.Policy{crdPolicy("api", func(p *crd.Policy) {
					if change == "selector" {
						p.RequireApproval = true
					} else {
						p.Scale.Enabled = true
						p.Scale.MaxReplicas = 5
					}
				})})
			case "recovered":
				o.Status.Conditions = nil
			case "max":
				o.Spec.MaxReplicas = 5
			case "target":
				w.UID = "new"
			}
			if _, err = ds.Update(ctx, w, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			o.ResourceVersion = "7"
			if _, err = h.deps.Client.AutoscalingV2().HorizontalPodAutoscalers("default").Update(ctx, o, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			msg, err := ApproveFix(ctx, h.deps, id, approver)
			if change == "unchanged" {
				if err != nil || maxReplicas(t, h) != 6 {
					t.Fatalf("approval: %s %v", msg, err)
				}
				checkApprovalPatch(t, h, "horizontalpodautoscalers", "hpa", "7")
				return
			}
			if change == "selector" {
				if err != nil || !strings.Contains(msg, "manual approval") {
					t.Fatalf("labels did not reach policy: %s %v", msg, err)
				}
			} else if !errors.Is(err, ErrApprovalStale) {
				t.Fatalf("stale change: %s %v", msg, err)
			}
			if maxReplicas(t, h) != o.Spec.MaxReplicas || onlyApproval(t, h.deps).Result != "blocked" {
				t.Fatal("stale target changed")
			}
			if _, err := ApproveFix(ctx, h.deps, id, approver); !errors.Is(err, ErrApprovalDecided) {
				t.Fatal("stale approval replayed")
			}
		})
	}
}

func checkApprovalPatch(t *testing.T, h *findingHarness, resourceName, uid, version string) {
	t.Helper()
	for _, a := range fakeOf(h).Actions() {
		if a.GetVerb() == "patch" && a.GetResource().Resource == resourceName {
			var guarded struct {
				Metadata metav1.ObjectMeta `json:"metadata"`
			}
			if err := json.Unmarshal(a.(kt.PatchAction).GetPatch(), &guarded); err != nil || string(guarded.Metadata.UID) != uid || guarded.Metadata.ResourceVersion != version {
				t.Fatalf("unguarded %s patch: %+v", resourceName, guarded.Metadata)
			}
			return
		}
	}
	t.Fatalf("no %s patch", resourceName)
}

func approvalMeta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Namespace: "default", UID: types.UID(name + "-id"), ResourceVersion: "11", Generation: 2}
}

func TestApprovalPreconditions(t *testing.T) {
	for _, action := range []string{"resume", "pvc", "cron", "pods", "cpu"} {
		for _, stale := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stale=%t", action, stale), func(t *testing.T) {
				ctx := context.Background()
				yes := true
				class := "expand"
				d := &appsv1.Deployment{ObjectMeta: approvalMeta("api"), Spec: appsv1.DeploymentSpec{Paused: true}}
				claim := &corev1.PersistentVolumeClaim{ObjectMeta: approvalMeta("data")}
				claim.Spec.StorageClassName = &class
				sc := &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}, AllowVolumeExpansion: &yes}
				cron := &batchv1.CronJob{ObjectMeta: approvalMeta("nightly")}
				ds := &appsv1.DaemonSet{ObjectMeta: approvalMeta("daemon")}
				pod := &corev1.Pod{ObjectMeta: approvalMeta("daemon-x")}
				pod.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(ds, appsv1.SchemeGroupVersion.WithKind("DaemonSet"))}
				pod.Spec.Containers = []corev1.Container{{Name: "app", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}}}}
				ds.Spec.Template.Spec = *pod.Spec.DeepCopy()
				h := storedHarness(t, d, claim, sc, cron, ds, pod)
				var m *mutation
				switch action {
				case "resume":
					m = proposeResume(h.deps, d)
				case "pvc":
					m = proposeExpandPVC(h.deps, claim, 12)
				case "cron":
					m = proposeRunNow(h.deps, cron, testNow)
				case "pods":
					m = proposeDeleteStuck(h.deps, ds, []string{pod.Name}, map[string]types.UID{pod.Name: pod.UID})
				case "cpu":
					var err error
					m, err = proposeCPULimit(h.deps, pod, "app", resource.NewMilliQuantity(650, resource.DecimalSI))
					if err != nil {
						t.Fatal(err)
					}
				}
				id := queuedFix(t, h, m)
				if stale {
					var err error
					switch action {
					case "resume":
						d.Spec.Paused = false
						_, err = h.deps.Client.AppsV1().Deployments("default").Update(ctx, d, metav1.UpdateOptions{})
					case "pvc":
						no := false
						sc.AllowVolumeExpansion = &no
						_, err = h.deps.Client.StorageV1().StorageClasses().Update(ctx, sc, metav1.UpdateOptions{})
					case "cron":
						cron.ResourceVersion = "12"
						_, err = h.deps.Client.BatchV1().CronJobs("default").Update(ctx, cron, metav1.UpdateOptions{})
					case "pods":
						pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
						_, err = h.deps.Client.CoreV1().Pods("default").UpdateStatus(ctx, pod, metav1.UpdateOptions{})
					case "cpu":
						ds.Spec.Template.Spec.Containers = nil
						_, err = h.deps.Client.AppsV1().DaemonSets("default").Update(ctx, ds, metav1.UpdateOptions{})
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				fakeOf(h).ClearActions()
				msg, err := ApproveFix(ctx, h.deps, id, approver)
				if stale {
					if !errors.Is(err, ErrApprovalStale) || onlyApproval(t, h.deps).Result != "blocked" {
						t.Fatalf("not rejected: %s %v", msg, err)
					}
					for _, a := range fakeOf(h).Actions() {
						if a.GetResource().Resource != "configmaps" && a.GetVerb() != "get" {
							t.Fatalf("unexpected write: %s", a.GetVerb())
						}
					}
					return
				}
				if err != nil || onlyApproval(t, h.deps).Result != "applied" {
					t.Fatalf("not applied: %s %v", msg, err)
				}
				switch action {
				case "resume":
					checkApprovalPatch(t, h, "deployments", "api-id", "11")
				case "pvc":
					checkApprovalPatch(t, h, "persistentvolumeclaims", "data-id", "11")
				case "cpu":
					checkApprovalPatch(t, h, "daemonsets", "daemon-id", "11")
				case "pods":
					for _, a := range fakeOf(h).Actions() {
						if a.GetVerb() == "delete" {
							pre := a.(kt.DeleteAction).GetDeleteOptions().Preconditions
							if pre == nil || pre.UID == nil || *pre.UID != pod.UID || pre.ResourceVersion == nil || *pre.ResourceVersion != "11" {
								t.Fatal("missing pod preconditions")
							}
							return
						}
					}
					t.Fatal("no delete")
				}
			})
		}
	}
}

func TestApprovalLegacyAndMissingTargets(t *testing.T) {
	h := storedHarness(t, testHPA())
	m := hpaFinding(h.deps).Proposal
	m.Fix.UID = ""
	id := queuedFix(t, h, m)
	if _, err := ApproveFix(context.Background(), h.deps, id, approver); !errors.Is(err, ErrApprovalStale) {
		t.Fatalf("legacy: %v", err)
	}
	if maxReplicas(t, h) != 4 {
		t.Fatal("legacy approval changed HPA")
	}
	ctx := context.Background()
	for _, kind := range []string{"deployment", "statefulset", "daemonset", "unsupported"} {
		if _, _, err := approvalWorkload(ctx, h.deps, "default", kind+"/missing"); !errors.Is(err, ErrApprovalStale) {
			t.Fatal(kind, err)
		}
	}
	for _, action := range []string{"resume_deployment", "expand_pvc", "run_cronjob_now", "delete_stuck_pods", "raise_hpa_max", "unknown"} {
		s := fixSpec{Action: action, Namespace: "default", Name: "missing"}
		if _, err := s.validate(ctx, h.deps); !errors.Is(err, ErrApprovalStale) {
			t.Fatal(action, err)
		}
	}
	missing := proposeHPAMax(h.deps, testHPA(), "deployment/missing", 6)
	if _, _, err := h.deps.Approvals.propose(h.deps, *missing, "", testNow); !errors.Is(err, ErrApprovalStale) {
		t.Fatalf("queued unbound target: %v", err)
	}
}

func TestApprovalCPUOwnerChain(t *testing.T) {
	ctx := context.Background()
	for _, change := range []string{"deployment", "statefulset", "missing-rs", "replaced-rs", "wrong-owner", "stale-pod", "rollout", "missing-pod", "no-uid"} {
		t.Run(change, func(t *testing.T) {
			dep := &appsv1.Deployment{ObjectMeta: approvalMeta("api")}
			rs := &appsv1.ReplicaSet{ObjectMeta: approvalMeta("api-xyz")}
			rs.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(dep, appsv1.SchemeGroupVersion.WithKind("Deployment"))}
			pod := &corev1.Pod{ObjectMeta: approvalMeta("api-xyz-1")}
			pod.Labels = map[string]string{"pod-template-hash": "xyz"}
			pod.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(rs, appsv1.SchemeGroupVersion.WithKind("ReplicaSet"))}
			pod.Spec.Containers = []corev1.Container{{Name: "api", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}}}}
			dep.Spec.Template.Spec = *pod.Spec.DeepCopy()
			sts := &appsv1.StatefulSet{ObjectMeta: approvalMeta("db")}
			sts.Spec.Template.Spec = *pod.Spec.DeepCopy()
			if change == "statefulset" {
				pod.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(sts, appsv1.SchemeGroupVersion.WithKind("StatefulSet"))}
			}
			if change == "no-uid" {
				dep.UID = ""
			}
			h := storedHarness(t, dep, rs, pod, sts)
			m, err := proposeCPULimit(h.deps, pod, "api", resource.NewMilliQuantity(650, resource.DecimalSI))
			if err != nil {
				t.Fatal(err)
			}
			if change == "no-uid" {
				if _, _, err = h.deps.Approvals.propose(h.deps, *m, "", testNow); !errors.Is(err, ErrApprovalStale) {
					t.Fatal(err)
				}
				return
			}
			id := queuedFix(t, h, m)
			switch change {
			case "missing-rs":
				err = h.deps.Client.AppsV1().ReplicaSets("default").Delete(ctx, rs.Name, metav1.DeleteOptions{})
			case "replaced-rs", "wrong-owner":
				if change == "wrong-owner" {
					rs.OwnerReferences[0].UID = "other"
				} else {
					rs.UID = "new"
				}
				_, err = h.deps.Client.AppsV1().ReplicaSets("default").Update(ctx, rs, metav1.UpdateOptions{})
			case "missing-pod":
				err = h.deps.Client.CoreV1().Pods("default").Delete(ctx, pod.Name, metav1.DeleteOptions{})
			case "stale-pod":
				pod.UID = "other"
				_, err = h.deps.Client.CoreV1().Pods("default").Update(ctx, pod, metav1.UpdateOptions{})
			case "rollout":
				dep.Generation++
				_, err = h.deps.Client.AppsV1().Deployments("default").Update(ctx, dep, metav1.UpdateOptions{})
			}
			if err != nil {
				t.Fatal(err)
			}
			msg, err := ApproveFix(ctx, h.deps, id, approver)
			if change == "deployment" || change == "statefulset" {
				if err != nil || !strings.Contains(msg, "raised") {
					t.Fatalf("%s %v", msg, err)
				}
				if change == "deployment" {
					checkApprovalPatch(t, h, "deployments", "api-id", "11")
				} else {
					checkApprovalPatch(t, h, "statefulsets", "db-id", "11")
				}
			} else if !errors.Is(err, ErrApprovalStale) {
				t.Fatalf("expected stale target: %s %v", msg, err)
			}
		})
	}
}

func TestApprovalChangedPodSet(t *testing.T) {
	ds := &appsv1.DaemonSet{ObjectMeta: approvalMeta("ds")}
	first := &corev1.Pod{ObjectMeta: approvalMeta("one")}
	first.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(ds, appsv1.SchemeGroupVersion.WithKind("DaemonSet"))}
	h := storedHarness(t, ds, first)
	proposal := proposeDeleteStuck(h.deps, ds, []string{"one", "two"}, map[string]types.UID{"one": first.UID, "two": "missing"})
	id := queuedFix(t, h, proposal)
	if _, err := ApproveFix(context.Background(), h.deps, id, approver); !errors.Is(err, ErrApprovalStale) {
		t.Fatal(err)
	}
	if _, err := h.deps.Client.CoreV1().Pods("default").Get(context.Background(), "one", metav1.GetOptions{}); err != nil {
		t.Fatal("deleted before validating whole set", err)
	}
}

func TestApprovalNewIdentityGetsNewProposal(t *testing.T) {
	h := storedHarness(t, testHPA())
	o := testHPA()
	a := queuedFix(t, h, proposeHPAMax(h.deps, o, "deployment/web", 6))
	o.UID = "new"
	b := queuedFix(t, h, proposeHPAMax(h.deps, o, "deployment/web", 6))
	if a == b {
		t.Fatal("replacement inherited old approval")
	}
}

// TEST-08: check the request actually stored by the API, including refusals.
func TestExpansionApprovalMatrix(t *testing.T) {
	for _, tc := range []string{"allowed", "unsupported", "no-class", "stale", "shrink", "rejected"} {
		t.Run(tc, func(t *testing.T) {
			ctx := context.Background()
			class := "lab"
			allowed := tc != "unsupported"
			sc := &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}, AllowVolumeExpansion: &allowed}
			pvc := &corev1.PersistentVolumeClaim{ObjectMeta: approvalMeta("data")}
			pvc.Spec.StorageClassName = &class
			if tc == "no-class" {
				pvc.Spec.StorageClassName = nil
			}
			pvc.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}
			h := storedHarness(t, pvc, sc)
			size := int64(12)
			if tc == "shrink" {
				size = 8
			}
			id := queuedFix(t, h, proposeExpandPVC(h.deps, pvc, size))
			claims := h.deps.Client.CoreV1().PersistentVolumeClaims("default")
			if tc == "stale" {
				pvc.ResourceVersion = "new-version"
				if _, err := claims.Update(ctx, pvc, metav1.UpdateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "rejected" {
				if err := RejectFix(h.deps, id, approver); err != nil {
					t.Fatal(err)
				}
			}
			_, err := ApproveFix(ctx, h.deps, id, approver)
			want, patches := "10Gi", 0
			switch tc {
			case "allowed":
				if err != nil {
					t.Fatal(err)
				}
				want, patches = "12Gi", 1
			case "rejected":
				if !errors.Is(err, ErrApprovalDecided) {
					t.Fatalf("rejected request: %v", err)
				}
			default:
				if !errors.Is(err, ErrApprovalStale) {
					t.Fatalf("expected stale refusal: %v", err)
				}
			}
			current, err := claims.Get(ctx, "data", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range fakeOf(h).Actions() {
				if a.GetVerb() == "patch" && a.GetResource().Resource == "persistentvolumeclaims" {
					patches--
				}
			}
			if patches != 0 || current.Spec.Resources.Requests.Storage().Cmp(resource.MustParse(want)) != 0 {
				t.Fatalf("unexpected patch count or size: want %s", want)
			}
		})
	}
}

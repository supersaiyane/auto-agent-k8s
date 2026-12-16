//go:build kindsafety

package kube

import (
	"context"
	"errors"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	storage "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/supersaiyane/auto-agent-k8s/internal/policy"
)

func TestKindPVC(t *testing.T) {
	cfg, c := recoveryConfig(t)
	witness, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pvcCases(t, c, witness, false)
}

func TestSafetyPVC(t *testing.T) {
	c := fake.NewSimpleClientset()
	pvcCases(t, c, c, true)
}

// Use unmounted, prebound fixtures. No CSI driver or backing disk is required
// to check whether Kubernetes accepts the requested size.
func pvcCases(t *testing.T, c, witness kubernetes.Interface, offline bool) {
	for _, tc := range []string{"unsupported", "no-class", "revoked", "stale", "shrink", "rejected", "allowed"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			ns := "claim-" + tc
			_, err := c.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}}, meta.CreateOptions{})
			mustCreate(t, err)
			class := ns
			const driver = "fixture.auto-agent.test"
			classes := c.StorageV1().StorageClasses()
			if tc == "no-class" {
				class = ""
			} else {
				sc := &storage.StorageClass{ObjectMeta: meta.ObjectMeta{Name: class}, Provisioner: driver, AllowVolumeExpansion: new(tc != "unsupported")}
				_, err = classes.Create(ctx, sc, meta.CreateOptions{})
				mustCreate(t, err)
			}
			size := core.ResourceList{core.ResourceStorage: resource.MustParse("2Gi")}
			modes := []core.PersistentVolumeAccessMode{core.ReadWriteOnce}
			// Bind from the claim by volume name. Leave the claim UID to the controller.
			pv := &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: ns}, Spec: core.PersistentVolumeSpec{
				StorageClassName: class, AccessModes: modes, Capacity: size, PersistentVolumeReclaimPolicy: core.PersistentVolumeReclaimRetain,

				PersistentVolumeSource: core.PersistentVolumeSource{CSI: &core.CSIPersistentVolumeSource{Driver: driver, VolumeHandle: ns}},
			}}
			_, err = c.CoreV1().PersistentVolumes().Create(ctx, pv, meta.CreateOptions{})
			mustCreate(t, err)
			claims := c.CoreV1().PersistentVolumeClaims(ns)
			pvc := &core.PersistentVolumeClaim{ObjectMeta: meta.ObjectMeta{Name: "data", Namespace: ns}, Spec: core.PersistentVolumeClaimSpec{VolumeName: ns, StorageClassName: &class, AccessModes: modes, Resources: core.VolumeResourceRequirements{Requests: size}}}
			cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: ApprovalsConfigMap, Namespace: ns}}
			if offline {
				pvc.UID = "claim"
				pvc.ResourceVersion = "1"
				pvc.Status = core.PersistentVolumeClaimStatus{Phase: core.ClaimBound, Capacity: size}
				cm.ResourceVersion = "1"
			}
			_, err = c.CoreV1().ConfigMaps(ns).Create(ctx, cm, meta.CreateOptions{})
			mustCreate(t, err)
			_, err = claims.Create(ctx, pvc, meta.CreateOptions{})
			mustCreate(t, err)
			err = wait.PollUntilContextTimeout(ctx, time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
				var e error
				pvc, e = claims.Get(ctx, "data", meta.GetOptions{})
				return e == nil && pvc.Status.Phase == core.ClaimBound && pvc.Status.Capacity.Storage().Cmp(resource.MustParse("2Gi")) == 0, e
			})
			if err != nil {
				t.Fatalf("waiting for %s/data to bind to %s with 2Gi: %v", ns, ns, err)
			}
			d := newFindingHarness(t).deps
			t.Cleanup(d.Dedup.Stop)
			openGuardrails(d)
			d.Client = c
			p := d.Policy()
			p.WatchNamespaces, p.FixNamespaces, p.FixCeiling = policy.NamespaceSet(ns), policy.NamespaceSet(ns), policy.NamespaceSet(ns)
			queue := func(k kubernetes.Interface) *Approvals {
				return NewApprovals(30*time.Minute, []string{approver}).StoreIn(k, ns)
			}
			d.Approvals = queue(c)
			target := int64(3)
			if tc == "shrink" {
				target = 1
			}
			proposal, _, err := d.Approvals.propose(d, *proposeExpandPVC(d, pvc, target), "expansion", testNow)
			if err != nil {
				t.Fatal(err)
			}
			if tc == "stale" {
				pvc.Labels = map[string]string{"changed": "true"}
				if offline {
					pvc.ResourceVersion = "2"
				}
				_, err = claims.Update(ctx, pvc, meta.UpdateOptions{})
				mustCreate(t, err)
			}
			if tc == "revoked" {
				sc, e := classes.Get(ctx, class, meta.GetOptions{})
				if e != nil {
					t.Fatal(e)
				}
				sc.AllowVolumeExpansion = new(false)
				_, err = classes.Update(ctx, sc, meta.UpdateOptions{})
				mustCreate(t, err)
			}
			if tc == "rejected" {
				if err = RejectFix(d, proposal.id, approver); err != nil {
					t.Fatal(err)
				}
			}
			d.Approvals = queue(witness)
			msg, err := ApproveFix(ctx, d, proposal.id, approver)
			v := onlyApproval(t, d)
			want := "2Gi"
			switch tc {
			case "allowed":
				if err != nil || v.Result != "applied" {
					t.Fatalf("approval: %+v %s %v", v, msg, err)
				}
				want = "3Gi"
			case "rejected":
				if !errors.Is(err, ErrApprovalDecided) || v.State != approvalRejected {
					t.Fatalf("rejection: %+v %v", v, err)
				}
			default:
				if !errors.Is(err, ErrApprovalStale) || v.Result != "blocked" {
					t.Fatalf("expected refusal: %+v %s %v", v, msg, err)
				}
			}
			if _, err = ApproveFix(ctx, d, proposal.id, approver); !errors.Is(err, ErrApprovalDecided) {
				t.Fatalf("replay: %v", err)
			}
			got, err := witness.CoreV1().PersistentVolumeClaims(ns).Get(ctx, "data", meta.GetOptions{})
			if err != nil || got.UID != pvc.UID || got.Spec.Resources.Requests.Storage().Cmp(resource.MustParse(want)) != 0 {
				t.Fatalf("expected original claim requesting %s: %v", want, err)
			}
			t.Logf("%s: request %s, capacity %s, replay refused", tc, want, got.Status.Capacity.Storage().String())
		})
	}
}

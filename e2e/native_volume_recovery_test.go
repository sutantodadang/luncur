//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

// TestNativeCSIRecovery is an operator-invoked staging drill, not a mock CSI
// test. It allocates two volumes and a retained snapshot in a NEW namespace.
// No automatic cleanup: the administrator must verify retained storage costs
// and delete only the drill's resources/backend snapshot after collecting evidence.
func TestNativeCSIRecovery(t *testing.T) {
	if os.Getenv("LUNCUR_CSI_E2E") != "1" {
		t.Skip("explicit real CSI staging drill not enabled")
	}
	kubeconfig, kubeContext := os.Getenv("KUBECONFIG"), os.Getenv("LUNCUR_CSI_CONTEXT")
	storage, snapshotClass := os.Getenv("LUNCUR_CSI_STORAGE_CLASS"), os.Getenv("LUNCUR_CSI_SNAPSHOT_CLASS")
	image := os.Getenv("LUNCUR_CSI_TEST_IMAGE")
	if kubeconfig == "" || kubeContext == "" || storage == "" || snapshotClass == "" || !strings.Contains(image, "@sha256:") {
		t.Fatal("explicit kubeconfig, staging context, storage/snapshot classes and reviewed digest-pinned shell test image required")
	}
	size := os.Getenv("LUNCUR_CSI_SIZE")
	if size == "" {
		size = "1Gi"
	}
	loading := clientcmd.NewDefaultClientConfigLoadingRules()
	loading.ExplicitPath = kubeconfig
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Minute)
	defer cancel()
	ns := "luncur-csi-drill-" + string(uuid.NewUUID())[:8]
	t.Logf("CSI drill namespace: %s (context %s); retained snapshot and both test PVCs require explicit cleanup", ns, kubeContext)
	create := func(r dynamic.ResourceInterface, obj map[string]any) *unstructured.Unstructured {
		t.Helper()
		out, e := r.Create(ctx, &unstructured.Unstructured{Object: obj}, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	create(client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}), map[string]any{
		"apiVersion": "v1", "kind": "Namespace",
		"metadata": map[string]any{"name": ns, "labels": map[string]any{"pod-security.kubernetes.io/enforce": "restricted"}},
	})
	pvcs := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}).Namespace(ns)
	pods := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}).Namespace(ns)
	snapshots := client.Resource(schema.GroupVersionResource{Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshots"}).Namespace(ns)
	source := create(pvcs, map[string]any{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": map[string]any{"name": "source", "namespace": ns},
		"spec": map[string]any{"storageClassName": storage, "volumeMode": "Filesystem", "accessModes": []any{"ReadWriteOnce"},
			"resources": map[string]any{"requests": map[string]any{"storage": size}}},
	})
	marker := string(uuid.NewUUID())
	probe := func(name, pvc, command string) {
		t.Helper()
		pod := create(pods, map[string]any{
			"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": name, "namespace": ns},
			"spec": map[string]any{
				"restartPolicy": "Never", "automountServiceAccountToken": false,
				"securityContext": map[string]any{"runAsNonRoot": true, "runAsUser": int64(1000), "fsGroup": int64(1000),
					"seccompProfile": map[string]any{"type": "RuntimeDefault"}},
				"containers": []any{map[string]any{
					"name": "probe", "image": image, "command": []any{"sh", "-ec", command, "probe", marker},
					"securityContext": map[string]any{"allowPrivilegeEscalation": false, "capabilities": map[string]any{"drop": []any{"ALL"}}},
					"resources":       map[string]any{"requests": map[string]any{"cpu": "10m", "memory": "32Mi"}, "limits": map[string]any{"cpu": "100m", "memory": "64Mi"}},
					"volumeMounts":    []any{map[string]any{"name": "data", "mountPath": "/data"}},
				}},
				"volumes": []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": pvc}}},
			},
		})
		if err := wait.PollUntilContextCancel(ctx, time.Second, true, func(c context.Context) (bool, error) {
			current, e := pods.Get(c, name, metav1.GetOptions{})
			if e != nil {
				return false, e
			}
			phase, _, _ := unstructured.NestedString(current.Object, "status", "phase")
			if phase == "Failed" {
				return false, fmt.Errorf("storage probe %s failed; inspect its logs", name)
			}
			return phase == "Succeeded", nil
		}); err != nil {
			t.Fatal(err)
		}
		// Delete only this test's completed Pod and wait for it to disappear
		// before snapshotting; never delete a replacement with the same name.
		uid := pod.GetUID()
		if err := pods.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil {
			t.Fatal(err)
		}
		if err := wait.PollUntilContextCancel(ctx, time.Second, true, func(c context.Context) (bool, error) {
			_, e := pods.Get(c, name, metav1.GetOptions{})
			if apierrors.IsNotFound(e) {
				return true, nil
			}
			return false, e
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Writing a synthetic marker is the only data operation, and works with
	// Immediate and WaitForFirstConsumer StorageClasses.
	probe("writer", "source", `printf '%s' "$1" > /data/marker; sync`)
	o := native.SnapshotVolumeOptions{Namespace: ns, Claim: "source", ClaimUID: source.GetUID(), Name: "backup",
		SnapshotClass: snapshotClass, ConfirmQuiesced: true}
	if _, err := native.CreateVolumeSnapshot(ctx, client, o); err != nil {
		t.Fatalf("snapshot dry-run: %v", err)
	}
	o.Apply = true
	snap, err := native.CreateVolumeSnapshot(ctx, client, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextCancel(ctx, time.Second, true, func(c context.Context) (bool, error) {
		current, e := snapshots.Get(c, snap.Name, metav1.GetOptions{})
		if e != nil {
			return false, e
		}
		if current.GetUID() != snap.UID {
			return false, fmt.Errorf("snapshot UID changed")
		}
		ready, _, _ := unstructured.NestedBool(current.Object, "status", "readyToUse")
		return ready, nil
	}); err != nil {
		t.Fatal(err)
	}
	r := native.RestoreVolumeOptions{Namespace: ns, Snapshot: snap.Name, SnapshotUID: snap.UID, Name: "restored",
		StorageClass: storage, Size: size, AccessMode: "ReadWriteOnce"}
	if _, err = native.RestoreVolumeSnapshot(ctx, client, r); err != nil {
		t.Fatalf("restore dry-run: %v", err)
	}
	r.Apply = true
	restored, err := native.RestoreVolumeSnapshot(ctx, client, r)
	if err != nil {
		t.Fatal(err)
	}
	probe("reader", "restored", `test "$(cat /data/marker)" = "$1"`)
	original, err := pvcs.Get(ctx, source.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	target, err := pvcs.Get(ctx, restored.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	oldPV, _, _ := unstructured.NestedString(original.Object, "spec", "volumeName")
	newPV, _, _ := unstructured.NestedString(target.Object, "spec", "volumeName")
	phase, _, _ := unstructured.NestedString(target.Object, "status", "phase")
	if original.GetUID() != source.GetUID() || target.GetUID() != restored.UID || oldPV == "" || newPV == "" || oldPV == newPV || phase != "Bound" {
		t.Fatal("restore did not retain original claim and create a distinct bound volume")
	}
	t.Logf("restored marker verified on distinct bound volume in %s; clean up drill storage explicitly", ns)
}

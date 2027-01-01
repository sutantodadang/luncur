package native

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

const snapshotGroup = "snapshot.storage.k8s.io"

var (
	recoveryPVC             = schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}
	recoveryPV              = schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumes"}
	recoverySC              = schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}
	recoverySnapshot        = schema.GroupVersionResource{Group: snapshotGroup, Version: "v1", Resource: "volumesnapshots"}
	recoverySnapshotClass   = schema.GroupVersionResource{Group: snapshotGroup, Version: "v1", Resource: "volumesnapshotclasses"}
	recoverySnapshotContent = schema.GroupVersionResource{Group: snapshotGroup, Version: "v1", Resource: "volumesnapshotcontents"}
)

// SnapshotVolumeOptions requests a retained CSI snapshot of a reviewed,
// quiesced, bound filesystem claim. It never modifies the claim or its workload.
type SnapshotVolumeOptions struct {
	Namespace, Claim, Name, SnapshotClass string
	ClaimUID                              types.UID
	ConfirmQuiesced, Apply                bool
}

// RestoreVolumeOptions requests a new filesystem PVC from a reviewed,
// ready namespace-local snapshot. It never overwrites an existing volume.
type RestoreVolumeOptions struct {
	Namespace, Snapshot, Name, StorageClass, Size, AccessMode string
	SnapshotUID                                               types.UID
	Apply                                                     bool
}

type VolumeRecoveryResult struct {
	Namespace string    `json:"namespace"`
	Name      string    `json:"name"`
	UID       types.UID `json:"uid,omitempty"`
	SourceUID types.UID `json:"sourceUID"`
	DryRun    bool      `json:"dryRun"`
}

// CreateVolumeSnapshot delegates actual snapshotting to the installed CSI
// driver and snapshot controller. A successful create is not a completed or
// application-consistent backup. Keep the source frozen through readyToUse.
func CreateVolumeSnapshot(ctx context.Context, client dynamic.Interface, o SnapshotVolumeOptions) (VolumeRecoveryResult, error) {
	if client == nil || !o.ConfirmQuiesced || !recoveryNames(o.Namespace, o.Claim, o.Name, o.SnapshotClass) || o.ClaimUID == "" {
		return VolumeRecoveryResult{}, fmt.Errorf("explicit namespace, claim/name/class, reviewed claim UID and quiescence confirmation required")
	}
	claim := client.Resource(recoveryPVC).Namespace(o.Namespace)
	pvc, err := claim.Get(ctx, o.Claim, metav1.GetOptions{})
	if err != nil {
		return VolumeRecoveryResult{}, fmt.Errorf("read source claim: %w", err)
	}
	pvName := stringField(pvc.Object, "spec", "volumeName")
	if !liveRecoveryObject(pvc, o.ClaimUID) || stringField(pvc.Object, "status", "phase") != "Bound" ||
		!filesystemMode(pvc) || len(validation.IsDNS1123Subdomain(pvName)) != 0 {
		return VolumeRecoveryResult{}, fmt.Errorf("source claim must be the reviewed live, bound filesystem PVC")
	}
	pv, err := client.Resource(recoveryPV).Get(ctx, pvName, metav1.GetOptions{})
	if err != nil {
		return VolumeRecoveryResult{}, fmt.Errorf("read bound PV: %w", err)
	}
	driver := stringField(pv.Object, "spec", "csi", "driver")
	if !liveRecoveryObject(pv, pv.GetUID()) || !filesystemMode(pv) || driver == "" ||
		stringField(pv.Object, "status", "phase") != "Bound" ||
		stringField(pv.Object, "spec", "claimRef", "uid") != string(o.ClaimUID) ||
		stringField(pv.Object, "spec", "claimRef", "namespace") != o.Namespace ||
		stringField(pv.Object, "spec", "claimRef", "name") != o.Claim {
		return VolumeRecoveryResult{}, fmt.Errorf("source PV must be a live CSI filesystem volume bound to the reviewed claim")
	}
	class, err := client.Resource(recoverySnapshotClass).Get(ctx, o.SnapshotClass, metav1.GetOptions{})
	if err != nil {
		return VolumeRecoveryResult{}, fmt.Errorf("read VolumeSnapshotClass: %w", err)
	}
	if !liveRecoveryObject(class, class.GetUID()) || stringField(class.Object, "driver") != driver ||
		stringField(class.Object, "deletionPolicy") != "Retain" {
		return VolumeRecoveryResult{}, fmt.Errorf("snapshot class must match the bound CSI driver and use Retain")
	}
	// Recheck source identity/version before create. Kubernetes has no atomic
	// precondition over a PVC and a newly created VolumeSnapshot.
	current, err := claim.Get(ctx, o.Claim, metav1.GetOptions{})
	if err != nil || !sameRecoveryObject(pvc, current) {
		return VolumeRecoveryResult{}, fmt.Errorf("source claim changed during review; freeze changes and retry")
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": snapshotGroup + "/v1", "kind": "VolumeSnapshot",
		"metadata": recoveryMetadata(o.Namespace, o.Name, "claim-uid", o.ClaimUID),
		"spec": map[string]any{
			"source":                  map[string]any{"persistentVolumeClaimName": o.Claim},
			"volumeSnapshotClassName": o.SnapshotClass,
		},
	}}
	return createRecoveryObject(ctx, client.Resource(recoverySnapshot).Namespace(o.Namespace), obj, o.ClaimUID, o.Apply)
}

// RestoreVolumeSnapshot validates both sides of the snapshot binding, CSI
// driver/mode and restore size before creating a new, namespace-local PVC.
// It cannot verify data integrity, database consistency or provisioning.
func RestoreVolumeSnapshot(ctx context.Context, client dynamic.Interface, o RestoreVolumeOptions) (VolumeRecoveryResult, error) {
	size, sizeErr := resource.ParseQuantity(o.Size)
	if client == nil || !recoveryNames(o.Namespace, o.Snapshot, o.Name, o.StorageClass) || o.SnapshotUID == "" ||
		sizeErr != nil || size.Sign() <= 0 || !recoveryAccessMode(o.AccessMode) {
		return VolumeRecoveryResult{}, fmt.Errorf("explicit namespace, snapshot/name/class, reviewed snapshot UID, positive size and one access mode required")
	}
	snapshots := client.Resource(recoverySnapshot).Namespace(o.Namespace)
	snapshot, err := snapshots.Get(ctx, o.Snapshot, metav1.GetOptions{})
	if err != nil {
		return VolumeRecoveryResult{}, fmt.Errorf("read source snapshot: %w", err)
	}
	contentName := stringField(snapshot.Object, "status", "boundVolumeSnapshotContentName")
	minimum, minErr := resource.ParseQuantity(stringField(snapshot.Object, "status", "restoreSize"))
	if !liveRecoveryObject(snapshot, o.SnapshotUID) || !recoveryReady(snapshot) ||
		len(validation.IsDNS1123Subdomain(contentName)) != 0 || minErr != nil || minimum.Sign() <= 0 || size.Cmp(minimum) < 0 {
		return VolumeRecoveryResult{}, fmt.Errorf("snapshot must be the reviewed ready snapshot with known restore size no larger than the requested PVC")
	}
	content, err := client.Resource(recoverySnapshotContent).Get(ctx, contentName, metav1.GetOptions{})
	if err != nil {
		return VolumeRecoveryResult{}, fmt.Errorf("read bound VolumeSnapshotContent: %w", err)
	}
	driver := stringField(content.Object, "spec", "driver")
	if !liveRecoveryObject(content, content.GetUID()) || !recoveryReady(content) || driver == "" ||
		stringField(content.Object, "spec", "sourceVolumeMode") != "Filesystem" ||
		stringField(content.Object, "spec", "deletionPolicy") != "Retain" ||
		stringField(content.Object, "spec", "volumeSnapshotRef", "uid") != string(o.SnapshotUID) ||
		stringField(content.Object, "spec", "volumeSnapshotRef", "namespace") != o.Namespace ||
		stringField(content.Object, "spec", "volumeSnapshotRef", "name") != o.Snapshot {
		return VolumeRecoveryResult{}, fmt.Errorf("snapshot content must be ready, retained, filesystem and bound to the reviewed snapshot UID")
	}
	class, err := client.Resource(recoverySC).Get(ctx, o.StorageClass, metav1.GetOptions{})
	if err != nil {
		return VolumeRecoveryResult{}, fmt.Errorf("read target StorageClass: %w", err)
	}
	if !liveRecoveryObject(class, class.GetUID()) || stringField(class.Object, "provisioner") != driver {
		return VolumeRecoveryResult{}, fmt.Errorf("target StorageClass must use the snapshot CSI driver")
	}
	current, err := snapshots.Get(ctx, o.Snapshot, metav1.GetOptions{})
	if err != nil || !sameRecoveryObject(snapshot, current) {
		return VolumeRecoveryResult{}, fmt.Errorf("source snapshot changed during review; freeze changes and retry")
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": recoveryMetadata(o.Namespace, o.Name, "snapshot-uid", o.SnapshotUID),
		"spec": map[string]any{
			"storageClassName": o.StorageClass, "volumeMode": "Filesystem",
			"accessModes": []any{o.AccessMode},
			"resources":   map[string]any{"requests": map[string]any{"storage": size.String()}},
			"dataSource":  map[string]any{"apiGroup": snapshotGroup, "kind": "VolumeSnapshot", "name": o.Snapshot},
		},
	}}
	return createRecoveryObject(ctx, client.Resource(recoveryPVC).Namespace(o.Namespace), obj, o.SnapshotUID, o.Apply)
}

func recoveryNames(namespace string, names ...string) bool {
	if len(validation.IsDNS1123Label(namespace)) != 0 {
		return false
	}
	for _, name := range names {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return false
		}
	}
	return true
}

func recoveryAccessMode(mode string) bool {
	switch mode {
	case "ReadWriteOnce", "ReadWriteOncePod", "ReadWriteMany", "ReadOnlyMany":
		return true
	default:
		return false
	}
}

func liveRecoveryObject(obj *unstructured.Unstructured, uid types.UID) bool {
	return obj != nil && uid != "" && obj.GetUID() == uid && obj.GetDeletionTimestamp() == nil
}

func sameRecoveryObject(before, after *unstructured.Unstructured) bool {
	return liveRecoveryObject(after, before.GetUID()) && before.GetResourceVersion() != "" &&
		before.GetResourceVersion() == after.GetResourceVersion()
}

func filesystemMode(obj *unstructured.Unstructured) bool {
	mode := stringField(obj.Object, "spec", "volumeMode")
	return mode == "" || mode == "Filesystem" // Kubernetes defaults omitted mode to Filesystem.
}

func recoveryReady(obj *unstructured.Unstructured) bool {
	ready, _, err := unstructured.NestedBool(obj.Object, "status", "readyToUse")
	_, hasError, errorErr := unstructured.NestedFieldNoCopy(obj.Object, "status", "error")
	return err == nil && ready && errorErr == nil && !hasError
}

func recoveryMetadata(namespace, name, key string, uid types.UID) map[string]any {
	return map[string]any{
		"name": name, "namespace": namespace,
		"annotations": map[string]any{Group + "/" + key: string(uid)},
	}
}

func createRecoveryObject(ctx context.Context, client dynamic.ResourceInterface, obj *unstructured.Unstructured, source types.UID, apply bool) (VolumeRecoveryResult, error) {
	opts := metav1.CreateOptions{FieldManager: "luncur-native-volume-cli", FieldValidation: metav1.FieldValidationStrict}
	if !apply {
		opts.DryRun = []string{metav1.DryRunAll}
	}
	created, err := client.Create(ctx, obj, opts)
	if err != nil {
		return VolumeRecoveryResult{}, fmt.Errorf("create %s %s/%s: %w; inspect this exact name before retrying", obj.GetKind(), obj.GetNamespace(), obj.GetName(), err)
	}
	return VolumeRecoveryResult{Namespace: created.GetNamespace(), Name: created.GetName(), UID: created.GetUID(), SourceUID: source, DryRun: !apply}, nil
}

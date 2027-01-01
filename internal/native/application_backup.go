package native

import (
	"context"
	"fmt"
	"maps"
	"reflect"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

const applicationBackupFormat = "luncur.application-backup/v1"

var backupNamespaceGVR = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}

// ApplicationBackup contains declarative desired state only. It excludes
// Kubernetes status, raw metadata, Secret/ConfigMap values, data volumes and
// external artifacts. Archive files must be protected like other manifests.
type ApplicationBackup struct {
	Format    string         `json:"format"`
	Cluster   string         `json:"cluster"`
	Namespace string         `json:"namespace"`
	Name      string         `json:"name"`
	UID       types.UID      `json:"uid"`
	Spec      Spec           `json:"spec"`
	Release   *ReleaseRecord `json:"release,omitempty"`
}

type BackupRestoreOptions struct {
	Namespace string
	Name      string
	SourceUID types.UID
	Release   ReleaseRef
	Apply     bool
}

type BackupRestoreResult struct {
	Namespace string      `json:"namespace"`
	Name      string      `json:"name"`
	UID       types.UID   `json:"uid,omitempty"`
	DryRun    bool        `json:"dryRun"`
	Staged    bool        `json:"staged,omitempty"`
	Release   *ReleaseRef `json:"release,omitempty"`
}

// ExportApplicationBackup preserves a bounded, digest-pinned desired spec and
// optionally its namespace-local immutable Release, not arbitrary metadata.
func ExportApplicationBackup(ctx context.Context, client dynamic.Interface, cluster, namespace, name string) (ApplicationBackup, error) {
	var out ApplicationBackup
	if client == nil || len(validation.IsDNS1123Label(cluster)) != 0 || len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1035Label(name)) != 0 {
		return out, fmt.Errorf("valid cluster ID, namespace and Application name required")
	}
	apps := client.Resource(ApplicationGVR).Namespace(namespace)
	app, err := apps.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return out, err
	}
	if app.GetDeletionTimestamp() != nil || app.GetResourceVersion() == "" {
		return out, fmt.Errorf("source Application must be persisted and must not be terminating")
	}
	spec, err := decodeSpec(app, true)
	if err != nil {
		return out, err
	}
	out = ApplicationBackup{Format: applicationBackupFormat, Cluster: cluster, Namespace: namespace, Name: name, UID: app.GetUID(), Spec: spec}
	if spec.ReleaseRef != nil {
		rel, err := ExportRelease(ctx, client, cluster, namespace, spec.ReleaseRef.Name)
		if err != nil {
			return ApplicationBackup{}, err
		}
		out.Release = &rel
	}
	if _, _, err := validateApplicationBackup(out); err != nil {
		return ApplicationBackup{}, err
	}
	current, err := apps.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ApplicationBackup{}, err
	}
	if current.GetUID() != app.GetUID() || current.GetResourceVersion() != app.GetResourceVersion() || current.GetDeletionTimestamp() != nil {
		return ApplicationBackup{}, fmt.Errorf("source Application changed during backup; retry after freezing edits")
	}
	return out, nil
}

// validateApplicationBackup validates archived desired state independently of
// API admission. It returns the normalized spec and exact required image.
func validateApplicationBackup(b ApplicationBackup) (Spec, string, error) {
	var empty Spec
	if b.Format != applicationBackupFormat || len(validation.IsDNS1123Label(b.Cluster)) != 0 ||
		len(validation.IsDNS1123Label(b.Namespace)) != 0 || len(validation.IsDNS1035Label(b.Name)) != 0 ||
		len(b.Name) > 55 || !(ReleaseRef{Name: b.Name, UID: b.UID}).valid() {
		return empty, "", fmt.Errorf("invalid Application backup format or origin identity")
	}
	// validateSpec fills defaults and normalizes quantity maps; do not mutate
	// the caller's archived maps during validation.
	s := b.Spec
	s.Resources.Requests = maps.Clone(s.Resources.Requests)
	s.Resources.Limits = maps.Clone(s.Resources.Limits)
	s, err := validateSpec(s, b.Name, s.Image != "", true)
	if err != nil {
		return empty, "", err
	}
	if s.ReleaseRef == nil {
		if b.Release != nil || len(s.Image) > 512 || !digestImage.MatchString(s.Image) {
			return empty, "", fmt.Errorf("backup requires a digest-pinned direct image or matching immutable Release")
		}
		// Apply the same image validation as Release admission (including
		// prohibition of URI schemes) for a direct digest.
		if _, err := validateBackupImage(ReleaseSpec{Image: s.Image}); err != nil {
			return empty, "", err
		}
		return s, s.Image, nil
	}
	r := b.Release
	if r == nil || r.Format != "luncur.release-archive/v1" || r.Cluster != b.Cluster ||
		r.Namespace != b.Namespace || r.Name != s.ReleaseRef.Name || r.UID != s.ReleaseRef.UID {
		return empty, "", fmt.Errorf("backup Release identity does not match the Application")
	}
	releaseSpec, err := validateBackupImage(r.Spec)
	if err != nil {
		return empty, "", err
	}
	return s, releaseSpec.Image, nil
}

func validateBackupImage(s ReleaseSpec) (ReleaseSpec, error) {
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&s)
	if err != nil {
		return ReleaseSpec{}, err
	}
	return decodeRelease(&unstructured.Unstructured{Object: map[string]any{"spec": spec}})
}

func backupCreateOptions(apply bool) metav1.CreateOptions {
	o := metav1.CreateOptions{FieldManager: "luncur-native-backup-cli", FieldValidation: metav1.FieldValidationStrict}
	if !apply {
		o.DryRun = []string{metav1.DryRunAll}
	}
	return o
}

func validateBackupRestore(b ApplicationBackup, o BackupRestoreOptions) (Spec, string, error) {
	if len(validation.IsDNS1123Label(o.Namespace)) != 0 || len(validation.IsDNS1035Label(o.Name)) != 0 ||
		len(o.Name) > 55 || o.SourceUID == "" || o.SourceUID != b.UID {
		return Spec{}, "", fmt.Errorf("valid destination namespace/name and exact reviewed source Application UID required")
	}
	return validateApplicationBackup(b)
}

// RestoreBackupRelease re-creates only immutable image metadata, under a new
// identity chosen by the caller. Existing Releases are never overwritten.
// The publisher must already have permission; no artifacts are copied.
func RestoreBackupRelease(ctx context.Context, client dynamic.Interface, b ApplicationBackup, o BackupRestoreOptions) (BackupRestoreResult, error) {
	var out BackupRestoreResult
	if client == nil {
		return out, fmt.Errorf("a Kubernetes client is required")
	}
	_, image, err := validateBackupRestore(b, o)
	if err != nil {
		return out, err
	}
	s := ReleaseSpec{Image: image}
	if b.Release != nil {
		s = b.Release.Spec
	}
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&s)
	if err != nil {
		return out, err
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": APIVersion, "kind": ReleaseKind,
		"metadata": map[string]any{"name": o.Name, "namespace": o.Namespace},
		"spec":     spec,
	}}
	rel, err := client.Resource(ReleaseGVR).Namespace(o.Namespace).Create(ctx, obj, backupCreateOptions(o.Apply))
	if err != nil {
		return out, fmt.Errorf("create restored Release: %w", err)
	}
	ref := ReleaseRef{Name: rel.GetName(), UID: rel.GetUID()}
	return BackupRestoreResult{Namespace: o.Namespace, Name: rel.GetName(), UID: rel.GetUID(), DryRun: !o.Apply, Release: &ref}, nil
}

// StageBackupApplication restores configuration only, rebinding to the
// independently restored and reviewed target Release UID. It starts no Pods,
// schedules no CronJobs and creates no public route. Activation is a separate
// reviewed operation after external configuration/data restore and cutover.
func StageBackupApplication(ctx context.Context, client dynamic.Interface, b ApplicationBackup, o BackupRestoreOptions) (BackupRestoreResult, error) {
	var out BackupRestoreResult
	if client == nil {
		return out, fmt.Errorf("a Kubernetes client is required")
	}
	spec, image, err := validateBackupRestore(b, o)
	if err != nil {
		return out, err
	}
	if !o.Release.valid() {
		return out, fmt.Errorf("reviewed target Release name and UID required")
	}
	ns, err := client.Resource(backupNamespaceGVR).Get(ctx, o.Namespace, metav1.GetOptions{})
	if err != nil {
		return out, err
	}
	if ns.GetUID() == "" || ns.GetDeletionTimestamp() != nil ||
		ns.GetLabels()["pod-security.kubernetes.io/enforce"] != "restricted" ||
		ns.GetLabels()["app.kubernetes.io/managed-by"] == "luncur" {
		return out, fmt.Errorf("live native destination namespace with restricted Pod Security required")
	}
	ref, targetRelease, err := ReadRelease(ctx, client, o.Namespace, o.Release.Name)
	if err != nil {
		return out, err
	}
	if ref != o.Release || targetRelease.Image != image || (b.Release != nil && !reflect.DeepEqual(targetRelease, b.Release.Spec)) {
		return out, fmt.Errorf("target Release identity or immutable spec does not match the reviewed backup")
	}

	spec.Image = ""
	spec.ReleaseRef = &ref
	spec.Route = nil
	spec.Scaling = nil
	if spec.Cron != nil {
		cron := *spec.Cron
		cron.Suspended = true
		spec.Cron = &cron
	} else {
		zero := int32(0)
		spec.Replicas = &zero
	}
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&spec)
	if err != nil {
		return out, err
	}
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": APIVersion, "kind": Kind,
		"metadata": map[string]any{"name": o.Name, "namespace": o.Namespace,
			"annotations": map[string]any{Group + "/backup-source-uid": string(b.UID), Group + "/backup-source-cluster": b.Cluster}},
		"spec": m,
	}}
	if _, err := validateSpec(spec, o.Name, false, true); err != nil {
		return out, err
	}
	created, err := client.Resource(ApplicationGVR).Namespace(o.Namespace).Create(ctx, app, backupCreateOptions(o.Apply))
	if err != nil {
		return out, fmt.Errorf("create suspended restored Application: %w", err)
	}
	return BackupRestoreResult{Namespace: o.Namespace, Name: created.GetName(), UID: created.GetUID(), DryRun: !o.Apply, Staged: true, Release: &ref}, nil
}

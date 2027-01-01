package native

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

var manualJobGVR = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}

// ManualJobOptions describes one explicitly requested run, not a reconciled
// workload. The caller must already have namespace-scoped permission to read
// Releases and create Jobs; normal application writers gain no permissions.
type ManualJobOptions struct {
	Namespace, Name       string
	Release               ReleaseRef
	Resources             Resources
	ConfigMapRefs         []string
	SecretRefs            []string
	ImagePullSecrets      []string
	GPUCount              int32
	ActiveDeadlineSeconds int64
	TTLSeconds            int64
	Apply                 bool
}

type ManualJobResult struct {
	Namespace string     `json:"namespace"`
	Name      string     `json:"name"`
	UID       string     `json:"uid,omitempty"`
	Release   ReleaseRef `json:"release"`
	DryRun    bool       `json:"dryRun"`
}

// RunManualJob creates only one named Job. The default is server-side dry
// run. No controller recreates deleted runs; Kubernetes owns execution, status
// and TTL cleanup. A Job is not an exactly-once guarantee; make work idempotent.
func RunManualJob(ctx context.Context, client dynamic.Interface, o ManualJobOptions) (ManualJobResult, error) {
	var result ManualJobResult
	if client == nil || len(validation.IsDNS1123Label(o.Namespace)) != 0 ||
		len(validation.IsDNS1123Label(o.Name)) != 0 || !o.Release.valid() {
		return result, fmt.Errorf("valid namespace, unique Job name and Release name/UID are required")
	}
	if o.ActiveDeadlineSeconds < 1 || o.ActiveDeadlineSeconds > 604800 || o.TTLSeconds < 3600 || o.TTLSeconds > 2592000 {
		return result, fmt.Errorf("active deadline must be 1–604800 seconds and TTL must be 3600–2592000 seconds")
	}

	// Deliberately limit the interface to the same reviewed pod configuration
	// as Applications. No command override, arbitrary service account, host
	// access, inline secret value or mutable image can enter this path.
	spec, err := validateSpec(Spec{
		Kind: "worker", ReleaseRef: &o.Release, Resources: o.Resources,
		GPUCount: o.GPUCount, ConfigMapRefs: o.ConfigMapRefs, SecretRefs: o.SecretRefs,
		ImagePullSecrets: o.ImagePullSecrets,
	}, o.Name, false, false)
	if err != nil {
		return result, err
	}
	ref, release, err := ReadRelease(ctx, client, o.Namespace, o.Release.Name)
	if err != nil {
		return result, err
	}
	if ref != o.Release {
		return result, fmt.Errorf("release UID mismatch; review the current Release before running")
	}
	spec.Image = release.Image
	labels := map[string]any{managedLabel: "luncur-native-job-cli"}
	pod := renderPodSpec(spec, labels)
	pod["restartPolicy"] = "Never"
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]any{
			"name": o.Name, "namespace": o.Namespace, "labels": labels,
			"annotations": map[string]any{
				Group + "/release-name": ref.Name,
				Group + "/release-uid":  string(ref.UID),
			},
		},
		"spec": map[string]any{
			"parallelism": int64(1), "completions": int64(1), "backoffLimit": int64(0),
			"activeDeadlineSeconds": o.ActiveDeadlineSeconds, "ttlSecondsAfterFinished": o.TTLSeconds,
			"template": map[string]any{"metadata": map[string]any{"labels": labels}, "spec": pod},
		},
	}}
	opts := metav1.CreateOptions{FieldManager: "luncur-native-job-cli", FieldValidation: metav1.FieldValidationStrict}
	if !o.Apply {
		opts.DryRun = []string{metav1.DryRunAll}
	}
	created, err := client.Resource(manualJobGVR).Namespace(o.Namespace).Create(ctx, obj, opts)
	if err != nil {
		// Never delete a colliding Job or automatically create a new name.
		return result, fmt.Errorf("create Job %s/%s: %w; if outcome is uncertain, inspect this exact name before retrying", o.Namespace, o.Name, err)
	}
	return ManualJobResult{Namespace: o.Namespace, Name: created.GetName(), UID: string(created.GetUID()), Release: ref, DryRun: !o.Apply}, nil
}

package native

import (
	"context"
	"encoding/json"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

// ReleaseRecord is a detached, versioned archive record, not a Kubernetes
// resource. It intentionally excludes arbitrary labels, annotations and
// managedFields. The UID identifies the original immutable release.
type ReleaseRecord struct {
	Format    string      `json:"format"`
	Cluster   string      `json:"cluster"`
	Namespace string      `json:"namespace"`
	Name      string      `json:"name"`
	UID       types.UID   `json:"uid"`
	CreatedAt metav1.Time `json:"createdAt"`
	Spec      ReleaseSpec `json:"spec"`
}

func releaseForAction(ctx context.Context, client dynamic.Interface, namespace, name string) (*unstructured.Unstructured, ReleaseSpec, error) {
	var spec ReleaseSpec
	if client == nil || len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Subdomain(name)) != 0 {
		return nil, spec, fmt.Errorf("valid namespace and Release name are required")
	}
	release, err := client.Resource(ReleaseGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, spec, err
	}
	ref := ReleaseRef{Name: name, UID: release.GetUID()}
	if !ref.valid() || release.GetDeletionTimestamp() != nil {
		return nil, spec, fmt.Errorf("release must have a UID and must not be terminating")
	}
	spec, err = decodeRelease(release)
	return release, spec, err
}

// ExportRelease reads only one release using the caller's Kubernetes
// identity. Uploading the record is the responsibility of an external storage
// client (e.g. aws s3 cp); release reconciliation never depends on that client.
func ExportRelease(ctx context.Context, client dynamic.Interface, cluster, namespace, name string) (ReleaseRecord, error) {
	if len(validation.IsDNS1123Label(cluster)) != 0 {
		return ReleaseRecord{}, fmt.Errorf("cluster ID must be a DNS label")
	}
	release, spec, err := releaseForAction(ctx, client, namespace, name)
	if err != nil {
		return ReleaseRecord{}, err
	}
	return ReleaseRecord{
		Format: "luncur.release-archive/v1", Cluster: cluster, Namespace: namespace,
		Name: release.GetName(), UID: release.GetUID(), CreatedAt: release.GetCreationTimestamp(), Spec: spec,
	}, nil
}

// PromoteRelease atomically switches the declared image source. It does not
// wait for a rollout, take controller ownership of other settings, or retry
// across a conflicting edit. Selecting an older Release performs a rollback of
// the image only. The Kubernetes API authorizes both reads and the patch.
func PromoteRelease(ctx context.Context, client dynamic.Interface, namespace, application, name string) (ReleaseRef, error) {
	if len(validation.IsDNS1035Label(application)) != 0 || len(application) > 55 {
		return ReleaseRef{}, fmt.Errorf("valid Application name is required")
	}
	release, _, err := releaseForAction(ctx, client, namespace, name)
	if err != nil {
		return ReleaseRef{}, err
	}
	ref := ReleaseRef{Name: release.GetName(), UID: release.GetUID()}
	apps := client.Resource(ApplicationGVR).Namespace(namespace)
	app, err := apps.Get(ctx, application, metav1.GetOptions{})
	if err != nil {
		return ReleaseRef{}, err
	}
	if app.GetUID() == "" || app.GetResourceVersion() == "" || app.GetDeletionTimestamp() != nil {
		return ReleaseRef{}, fmt.Errorf("application must be persisted and must not be terminating")
	}
	_, hasImage, err := unstructured.NestedFieldNoCopy(app.Object, "spec", "image")
	if err != nil {
		return ReleaseRef{}, fmt.Errorf("invalid Application spec: %w", err)
	}
	if !hasImage && stringField(app.Object, "spec", "releaseRef", "name") == ref.Name &&
		stringField(app.Object, "spec", "releaseRef", "uid") == string(ref.UID) {
		return ref, nil // already selected; don't generate a redundant API write
	}
	// JSON merge patch with resourceVersion provides an optimistic concurrency
	// guard and removes the direct image atomically with setting the reference.
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"resourceVersion": app.GetResourceVersion()},
		"spec":     map[string]any{"image": nil, "releaseRef": ref},
	})
	if err != nil {
		return ReleaseRef{}, err
	}
	if _, err := apps.Patch(ctx, application, types.MergePatchType, patch, metav1.PatchOptions{FieldManager: "luncur-native-release-cli"}); err != nil {
		return ReleaseRef{}, err
	}
	return ref, nil
}

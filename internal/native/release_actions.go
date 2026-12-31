package native

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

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

// ReadRelease returns the immutable identity and validated spec of one
// Release using the caller's existing namespace-scoped read permission.
func ReadRelease(ctx context.Context, client dynamic.Interface, namespace, name string) (ReleaseRef, ReleaseSpec, error) {
	release, spec, err := releaseForAction(ctx, client, namespace, name)
	if err != nil {
		return ReleaseRef{}, ReleaseSpec{}, err
	}
	return ReleaseRef{Name: release.GetName(), UID: release.GetUID()}, spec, nil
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

// ExportReleases streams a bounded, paginated namespace snapshot as NDJSON.
// Kubernetes continuation tokens preserve the list snapshot. Each page and
// record is finite, and invalid/expired pages fail without silently restarting.
// A caller must discard partial output on any error before external upload.
func ExportReleases(ctx context.Context, client dynamic.Interface, cluster, namespace string, maxRecords int, out io.Writer) error {
	if client == nil || out == nil || len(validation.IsDNS1123Label(cluster)) != 0 || len(validation.IsDNS1123Label(namespace)) != 0 {
		return fmt.Errorf("valid client, output, cluster ID and namespace are required")
	}
	if maxRecords < 1 || maxRecords > 10000 {
		return fmt.Errorf("max records must be between 1 and 10000")
	}
	enc := json.NewEncoder(out)
	releases := client.Resource(ReleaseGVR).Namespace(namespace)
	var token, snapshotVersion string
	count := 0
	for page := 0; page <= maxRecords; page++ {
		// Request one additional item at the limit to detect truncation.
		size := min(100, maxRecords-count+1)
		list, err := releases.List(ctx, metav1.ListOptions{Limit: int64(size), Continue: token})
		if err != nil {
			return fmt.Errorf("archive list after %d records: %w", count, err)
		}
		if page == 0 {
			snapshotVersion = list.GetResourceVersion()
		} else if list.GetResourceVersion() != snapshotVersion {
			return fmt.Errorf("archive list resource version changed")
		}
		for _, item := range list.Items {
			if err := ctx.Err(); err != nil {
				return err
			}
			if count == maxRecords {
				return fmt.Errorf("archive exceeds max records (%d); no complete archive was produced", maxRecords)
			}
			if item.GetNamespace() != namespace || !(ReleaseRef{Name: item.GetName(), UID: item.GetUID()}).valid() || item.GetDeletionTimestamp() != nil {
				return fmt.Errorf("invalid or terminating release in list: %s", item.GetName())
			}
			spec, err := decodeRelease(&item)
			if err != nil {
				return fmt.Errorf("archive release %s: %w", item.GetName(), err)
			}
			if err := enc.Encode(ReleaseRecord{Format: "luncur.release-archive/v1", Cluster: cluster, Namespace: namespace, Name: item.GetName(), UID: item.GetUID(), CreatedAt: item.GetCreationTimestamp(), Spec: spec}); err != nil {
				return fmt.Errorf("write archive release %s: %w", item.GetName(), err)
			}
			count++
		}
		next := list.GetContinue()
		if next == "" {
			return nil
		}
		if next == token {
			return fmt.Errorf("archive list continuation did not advance")
		}
		token = next
	}
	return fmt.Errorf("archive pagination limit exceeded")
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

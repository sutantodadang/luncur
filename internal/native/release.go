package native

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/cache"
)

const (
	ReleaseKind  = "Release"
	releaseIndex = "releaseName"
)

// ReleaseRef pins a namespace-local immutable Release by name and Kubernetes
// UID, preventing a deleted/recreated Release from silently changing a rollout.
type ReleaseRef struct {
	Name string    `json:"name"`
	UID  types.UID `json:"uid"`
}

func (r ReleaseRef) valid() bool {
	return len(validation.IsDNS1123Subdomain(r.Name)) == 0 && len(r.UID) > 0 &&
		len(r.UID) <= 128 && !strings.ContainsAny(string(r.UID), " \t\r\n")
}

// ReleaseSpec contains references only. The operator never fetches an
// artifact, stores credentials, executes a build or loads a blob into etcd.
type ReleaseSpec struct {
	Image          string        `json:"image"`
	SourceRevision string        `json:"sourceRevision,omitempty"`
	Artifacts      []ArtifactRef `json:"artifacts,omitempty"`
}

type ArtifactRef struct {
	Kind   string `json:"kind"`
	URI    string `json:"uri"`
	SHA256 string `json:"sha256"`
}

var (
	digestImage = regexp.MustCompile(`^[^@[:space:]]+@sha256:[a-f0-9]{64}$`)
	digest      = regexp.MustCompile(`^[a-f0-9]{64}$`)
	revision    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

func decodeRelease(obj *unstructured.Unstructured) (ReleaseSpec, error) {
	var release ReleaseSpec
	spec, ok, err := unstructured.NestedMap(obj.Object, "spec")
	if err != nil || !ok {
		return release, fmt.Errorf("release spec is required")
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(spec, &release); err != nil {
		return release, fmt.Errorf("invalid release spec")
	}
	if len(release.Image) > 512 || !digestImage.MatchString(release.Image) || strings.Contains(release.Image, "://") {
		return release, fmt.Errorf("release image must be pinned by a sha256 digest")
	}
	if release.SourceRevision != "" && !revision.MatchString(release.SourceRevision) {
		return release, fmt.Errorf("invalid source revision")
	}
	if len(release.Artifacts) > 16 {
		return release, fmt.Errorf("at most 16 artifact references are supported")
	}
	for _, artifact := range release.Artifacts {
		switch artifact.Kind {
		case "sbom", "provenance", "signature", "attestation", "logs", "artifact":
		default:
			return release, fmt.Errorf("invalid artifact kind")
		}
		// References are intentionally not resolved by the operator. Avoid
		// embedding signed URLs, userinfo, or possibly secret query strings.
		u, err := url.Parse(artifact.URI)
		if err != nil || len(artifact.URI) > 1024 || strings.ContainsAny(artifact.URI, " \t\r\n?#") ||
			u == nil || u.Host == "" || (u.Path == "" || u.Path == "/") || u.User != nil ||
			(u.Scheme != "https" && u.Scheme != "s3" && u.Scheme != "oci") ||
			!digest.MatchString(artifact.SHA256) {
			return release, fmt.Errorf("artifact must have a credential-free https, s3 or oci URI and a sha256 checksum")
		}
	}
	return release, nil
}

// Resolve using a live GET rather than the watch cache. A Release deletion,
// replacement or invalid spec must never cause an image change. Known
// invalid references wait for an Application/Release watch event; only
// transient API errors enter the rate-limited retry queue.
func (c *Controller) resolveRelease(ctx context.Context, ref ReleaseRef) (image string, failure state, err error) {
	obj, err := c.resource(ReleaseGVR).Get(ctx, ref.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", state{phase: "Failed", reason: "ReleaseNotFound", message: "Referenced Release does not exist"}, nil
	}
	if err != nil {
		return "", state{phase: "Failed", reason: "ReleaseLookupFailed", message: "Unable to read referenced Release; retrying"}, err
	}
	if obj.GetUID() != ref.UID || obj.GetDeletionTimestamp() != nil {
		return "", state{phase: "Failed", reason: "ReleaseUIDMismatch", message: "Referenced Release identity changed or is terminating"}, nil
	}
	release, err := decodeRelease(obj)
	if err != nil {
		return "", state{phase: "Failed", reason: "InvalidRelease", message: err.Error()}, nil
	}
	return release.Image, state{}, nil
}

func indexReleaseReference(obj any) ([]string, error) {
	app, ok := obj.(*unstructured.Unstructured)
	if !ok {
		return nil, nil
	}
	name, _, _ := unstructured.NestedString(app.Object, "spec", "releaseRef", "name")
	if name == "" {
		return nil, nil
	}
	return []string{name}, nil
}

// Use the reverse index instead of scanning all Applications per Release
// event. The work queue coalesces duplicate keys across watches.
func (c *Controller) enqueueRelease(indexer cache.Indexer, obj any) {
	if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = tomb.Obj
	}
	release, ok := obj.(*unstructured.Unstructured)
	if !ok || release.GetNamespace() != c.namespace {
		return
	}
	apps, err := indexer.ByIndex(releaseIndex, release.GetName())
	if err != nil {
		return // the index is registered before the informer starts
	}
	for _, app := range apps {
		c.enqueueApp(app)
	}
}

package nativebuild

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutantodadang/luncur/internal/native"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

// PublishRelease uses the caller's identity. The build controller cannot
// create Releases or promote Applications, even across namespaces.
func PublishRelease(ctx context.Context, client dynamic.Interface, buildNamespace, buildName, releaseNamespace, releaseName string) (*unstructured.Unstructured, error) {
	if client == nil || len(validation.IsDNS1123Label(buildNamespace)) != 0 || len(validation.IsDNS1123Label(releaseNamespace)) != 0 ||
		len(validation.IsDNS1123Subdomain(buildName)) != 0 || len(validation.IsDNS1123Subdomain(releaseName)) != 0 {
		return nil, fmt.Errorf("valid build and release namespaces and names are required")
	}
	b, err := client.Resource(BuildGVR).Namespace(buildNamespace).Get(ctx, buildName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	s := readState(b)
	generation, ok, _ := unstructured.NestedInt64(b.Object, "status", "observedGeneration")
	commit, _, _ := unstructured.NestedString(b.Object, "spec", "commit")
	host, path, repoOK := strings.Cut(s.repository, "/")
	imageRepo, digest, imageOK := strings.Cut(s.image, "@")
	if b.GetDeletionTimestamp() != nil || b.GetUID() == "" || !ok || generation != b.GetGeneration() ||
		s.phase != "Succeeded" || s.jobUID == "" || s.jobName != jobName(b) ||
		!repoOK || !validRegistryHost(host) || !validRepoPath(path) || len(s.repository) > 241 ||
		!imageOK || imageRepo != s.repository || !digestPattern.MatchString(digest) || !commitPattern.MatchString(commit) {
		return nil, fmt.Errorf("build has no verified successful image result")
	}
	release := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.ReleaseKind,
		"metadata": map[string]any{"name": releaseName, "namespace": releaseNamespace, "annotations": map[string]any{native.Group + "/source-build-uid": string(b.GetUID()), native.Group + "/source-build": buildNamespace + "/" + buildName}},
		"spec":     map[string]any{"image": s.image, "sourceRevision": commit},
	}}
	return client.Resource(native.ReleaseGVR).Namespace(releaseNamespace).Create(ctx, release, metav1.CreateOptions{})
}

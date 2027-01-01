package native

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

const artifactTestURI = "s3://artifacts/web/sbom.json"

func verificationRelease(t *testing.T, payload []byte) *unstructured.Unstructured {
	t.Helper()
	release := testRelease("v1", "release-uid", "a")
	sum := sha256.Sum256(payload)
	if err := unstructured.SetNestedSlice(release.Object, []any{map[string]any{
		"kind": "sbom", "uri": artifactTestURI, "sha256": hex.EncodeToString(sum[:]),
	}}, "spec", "artifacts"); err != nil {
		t.Fatal(err)
	}
	return release
}

func TestVerifyReleaseArtifactReadOnly(t *testing.T) {
	payload := []byte("restored synthetic artifact")
	obj := verificationRelease(t, payload)
	client := testClient(obj)
	ref := ReleaseRef{Name: obj.GetName(), UID: obj.GetUID()}
	result, err := VerifyReleaseArtifact(t.Context(), client, obj.GetNamespace(), ref, artifactTestURI, bytes.NewReader(payload), int64(len(payload)))
	if err != nil || result.Release != ref || result.Kind != "sbom" || result.Bytes != int64(len(payload)) {
		t.Fatalf("unexpected verified artifact %+v: %v", result, err)
	}
	if len(client.Actions()) != 2 {
		t.Fatal("expected identity checks before and after verifying")
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" || a.GetResource() != ReleaseGVR {
			t.Fatal("artifact verification performed unexpected API operation")
		}
	}
}

type neverArtifactReader struct{ t *testing.T }

func (n neverArtifactReader) Read([]byte) (int, error) {
	n.t.Fatal("unreviewed reference read artifact contents")
	return 0, errors.New("unreachable")
}

func TestVerifyReleaseArtifactRejectsWrongIdentityAndAmbiguity(t *testing.T) {
	payload := []byte("bytes")
	obj := verificationRelease(t, payload)
	for _, test := range []struct {
		name      string
		ref       ReleaseRef
		uri       string
		duplicate bool
	}{
		{"wrong UID", ReleaseRef{Name: "v1", UID: "different"}, artifactTestURI, false},
		{"wrong URI", ReleaseRef{Name: "v1", UID: "release-uid"}, "s3://other/path", false},
		{"duplicate URI", ReleaseRef{Name: "v1", UID: "release-uid"}, artifactTestURI, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			release := obj.DeepCopy()
			if test.duplicate {
				artifacts, _, _ := unstructured.NestedSlice(release.Object, "spec", "artifacts")
				artifacts = append(artifacts, artifacts[0])
				if err := unstructured.SetNestedSlice(release.Object, artifacts, "spec", "artifacts"); err != nil {
					t.Fatal(err)
				}
			}
			client := testClient(release)
			if _, err := VerifyReleaseArtifact(t.Context(), client, obj.GetNamespace(), test.ref, test.uri, neverArtifactReader{t}, 100); err == nil {
				t.Fatal("unreviewed artifact accepted")
			}
		})
	}
}

func TestVerifyReleaseArtifactRejectsCorruptionAndLimits(t *testing.T) {
	payload := []byte("bytes")
	release := verificationRelease(t, payload)
	ref := ReleaseRef{Name: release.GetName(), UID: release.GetUID()}
	for _, tc := range []struct {
		input, want string
		limit       int64
	}{
		{"corrupt", "checksum mismatch", 100},
		{"bytes", "byte limit", 4},
		{"bytes", "bounded byte limit", MaxArtifactVerificationBytes + 1},
	} {
		client := testClient(release)
		if _, err := VerifyReleaseArtifact(t.Context(), client, release.GetNamespace(), ref, artifactTestURI, strings.NewReader(tc.input), tc.limit); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("expected %q, got %v", tc.want, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := VerifyReleaseArtifact(ctx, testClient(release), release.GetNamespace(), ref, artifactTestURI, bytes.NewReader(payload), 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestVerifyReleaseArtifactDetectsReplacedRelease(t *testing.T) {
	payload := []byte("bytes")
	release := verificationRelease(t, payload)
	ref := ReleaseRef{Name: release.GetName(), UID: release.GetUID()}
	client := testClient(release)
	calls := 0
	client.PrependReactor("get", "releases", func(ktesting.Action) (bool, runtime.Object, error) {
		calls++
		obj := release.DeepCopy()
		if calls > 1 {
			obj.SetUID("replacement")
		}
		return true, obj, nil
	})
	if _, err := VerifyReleaseArtifact(t.Context(), client, release.GetNamespace(), ref, artifactTestURI, bytes.NewReader(payload), 100); err == nil {
		t.Fatal("replaced Release accepted")
	}
}

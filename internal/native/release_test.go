package native

import (
	"context"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/cache"
)

func testRelease(name, uid, hex string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": APIVersion, "kind": ReleaseKind,
		"metadata": map[string]any{"name": name, "namespace": "test-apps", "uid": uid},
		"spec": map[string]any{"image": "registry.example.com/web@sha256:" + strings.Repeat(hex, 64), "sourceRevision": "deadbeef",
			"artifacts": []any{map[string]any{"kind": "sbom", "uri": "s3://artifacts/web/sbom.json", "sha256": strings.Repeat("a", 64)}}},
	}}
}

func referenceRelease(t *testing.T, app, release *unstructured.Unstructured) {
	t.Helper()
	unstructured.RemoveNestedField(app.Object, "spec", "image")
	if err := unstructured.SetNestedMap(app.Object, map[string]any{"name": release.GetName(), "uid": string(release.GetUID())}, "spec", "releaseRef"); err != nil {
		t.Fatal(err)
	}
}

func TestNativeReleaseValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*unstructured.Unstructured)
	}{
		{"mutable tag", func(o *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(o.Object, "web:latest", "spec", "image")
		}},
		{"invalid digest", func(o *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(o.Object, "web@sha256:bad", "spec", "image")
		}},
		{"invalid revision", func(o *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(o.Object, "source revision", "spec", "sourceRevision")
		}},
		{"credential in URL", func(o *unstructured.Unstructured) {
			setArtifactURI(t, o, "https://user:secret@registry.example.com/sbom")
		}},
		{"signed URL", func(o *unstructured.Unstructured) {
			setArtifactURI(t, o, "https://registry.example.com/sbom?token=secret")
		}},
		{"inline data", func(o *unstructured.Unstructured) { setArtifactURI(t, o, "data:text/plain,blob") }},
		{"local file", func(o *unstructured.Unstructured) { setArtifactURI(t, o, "file:///etc/passwd") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := testRelease("v1", "release-uid", "a")
			tc.mutate(release)
			if _, err := decodeRelease(release); err == nil {
				t.Fatal("invalid release accepted")
			}
		})
	}
	if _, err := decodeRelease(testRelease("v1", "release-uid", "a")); err != nil {
		t.Fatal(err)
	}
}

func setArtifactURI(t *testing.T, obj *unstructured.Unstructured, uri string) {
	t.Helper()
	artifacts, _, err := unstructured.NestedSlice(obj.Object, "spec", "artifacts")
	if err != nil {
		t.Fatal(err)
	}
	artifacts[0].(map[string]any)["uri"] = uri
	if err := unstructured.SetNestedSlice(obj.Object, artifacts, "spec", "artifacts"); err != nil {
		t.Fatal(err)
	}
}

func TestNativeApplicationImageOrRelease(t *testing.T) {
	app := testApp()
	release := testRelease("v1", "release-uid", "a")
	// Existing direct-image mode remains supported.
	if _, err := decodeSpec(app, false); err != nil {
		t.Fatal(err)
	}
	referenceRelease(t, app, release)
	if s, err := decodeSpec(app, false); err != nil || s.ReleaseRef == nil || s.ReleaseRef.UID != release.GetUID() {
		t.Fatalf("release reference=%+v error=%v", s.ReleaseRef, err)
	}
	_ = unstructured.SetNestedField(app.Object, "web:latest", "spec", "image")
	if _, err := decodeSpec(app, false); err == nil {
		t.Fatal("image and release accepted together")
	}
	unstructured.RemoveNestedField(app.Object, "spec", "image")
	_ = unstructured.SetNestedField(app.Object, "", "spec", "releaseRef", "uid")
	if _, err := decodeSpec(app, false); err == nil {
		t.Fatal("unpinned release accepted")
	}
	unstructured.RemoveNestedField(app.Object, "spec", "releaseRef")
	if _, err := decodeSpec(app, false); err == nil {
		t.Fatal("missing image and release accepted")
	}
}

func TestNativeReleaseResolutionNeverMutatesWorkloadsOnInvalidRef(t *testing.T) {
	ctx := context.Background()
	app := testApp()
	release := testRelease("v1", "release-uid", "a")
	referenceRelease(t, app, release)
	client := testClient(app, release)
	c := testController(t, client, false)
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	dep := get(t, c, deploymentGVR, childName(app))
	containers, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "containers")
	if image := containers[0].(map[string]any)["image"]; image != stringField(release.Object, "spec", "image") {
		t.Fatalf("deployment image=%v", image)
	}
	current := get(t, c, ApplicationGVR, app.GetName())
	if stringField(current.Object, "status", "releaseRef", "uid") != string(release.GetUID()) || stringField(current.Object, "status", "resolvedImage") != stringField(release.Object, "spec", "image") {
		t.Fatalf("wrong resolved status: %v", current.Object["status"])
	}
	if err := c.resource(ReleaseGVR).Delete(ctx, release.GetName(), metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"ReleaseNotFound", "ReleaseUIDMismatch"} {
		if reason == "ReleaseUIDMismatch" {
			replacement := testRelease(release.GetName(), "replacement-uid", "b")
			if _, err := c.resource(ReleaseGVR).Create(ctx, replacement, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		client.ClearActions()
		if err := c.reconcile(ctx, app.GetName()); err != nil {
			t.Fatal(err)
		}
		for _, action := range client.Actions() {
			if action.GetResource() != ApplicationGVR && action.GetVerb() != "get" {
				t.Fatalf("invalid release modified workload: %s %s", action.GetVerb(), action.GetResource())
			}
		}
		current = get(t, c, ApplicationGVR, app.GetName())
		status := conditions(current.Object, "status", "conditions")
		if stringField(current.Object, "status", "phase") != "Failed" || status[0].(map[string]any)["reason"] != reason || stringField(current.Object, "status", "resolvedImage") != "" {
			t.Fatalf("expected unresolved %s: %v", reason, current.Object["status"])
		}
	}
}

func TestNativeReleaseReverseIndexQueuesOnlyReferences(t *testing.T) {
	release := testRelease("v1", "release-uid", "a")
	app := testApp()
	referenceRelease(t, app, release)
	other := testApp()
	other.SetName("other")
	referenceRelease(t, other, testRelease("v2", "other-uid", "b"))
	direct := testApp()
	direct.SetName("direct")
	client := testClient()
	c := testController(t, client, false)
	defer c.queue.ShutDown()
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{releaseIndex: indexReleaseReference})
	for _, obj := range []*unstructured.Unstructured{app, other, direct} {
		if err := indexer.Add(obj); err != nil {
			t.Fatal(err)
		}
	}
	c.enqueueRelease(indexer, cache.DeletedFinalStateUnknown{Obj: release})
	if c.queue.Len() != 1 {
		t.Fatalf("expected one indexed app, queued %d", c.queue.Len())
	}
	key, _ := c.queue.Get()
	if key != app.GetName() {
		t.Fatalf("unexpected app %s", key)
	}
	c.queue.Done(key)
}

func TestNativeReleaseInformerRepairsReferenceStatusAfterDeletion(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := testApp()
	release := testRelease("v1", "release-uid", "a")
	referenceRelease(t, app, release)
	client := testClient(app, release)
	c := testController(t, client, false)
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	waitFor := func(reason string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			current, err := c.resource(ApplicationGVR).Get(ctx, app.GetName(), metav1.GetOptions{})
			if err == nil {
				cs := conditions(current.Object, "status", "conditions")
				if len(cs) > 0 && cs[0].(map[string]any)["reason"] == reason {
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("did not observe %s", reason)
	}
	waitFor("RolloutPending")
	if err := c.resource(ReleaseGVR).Delete(ctx, release.GetName(), metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor("ReleaseNotFound")
	release.SetUID(types.UID("new-uid"))
	if _, err := c.resource(ReleaseGVR).Create(ctx, release, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor("ReleaseUIDMismatch")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("controller failed to stop")
	}
}

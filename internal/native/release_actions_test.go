package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ktesting "k8s.io/client-go/testing"
)

func TestNativeReleaseExportDoesNotIncludeArbitraryMetadata(t *testing.T) {
	release := testRelease("v1", "release-uid", "a")
	release.SetAnnotations(map[string]string{"sensitive": "do-not-export"})
	release.SetLabels(map[string]string{"sensitive": "do-not-export"})
	client := testClient(release)
	record, err := ExportRelease(context.Background(), client, "cluster-one", release.GetNamespace(), release.GetName())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if record.Format != "luncur.release-archive/v1" || record.UID != release.GetUID() ||
		record.Namespace != release.GetNamespace() || record.Cluster != "cluster-one" ||
		record.Spec.Image != stringField(release.Object, "spec", "image") || len(record.Spec.Artifacts) != 1 {
		t.Fatalf("unexpected archive record: %s", raw)
	}
	if strings.Contains(string(raw), "do-not-export") {
		t.Fatalf("export leaked arbitrary metadata")
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" || action.GetResource() != ReleaseGVR {
			t.Fatalf("archive touched unexpected resource %s", action.GetResource())
		}
	}
}

func TestNativeReleasePromotePreservesOtherSpecAndIsAtomic(t *testing.T) {
	ctx := context.Background()
	release := testRelease("v1", "release-uid", "a")
	app := testApp()
	app.SetResourceVersion("42")
	client := testClient(release, app)
	c := testController(t, client, false)
	ref, err := PromoteRelease(ctx, client, app.GetNamespace(), app.GetName(), release.GetName())
	if err != nil {
		t.Fatal(err)
	}
	if ref.UID != release.GetUID() {
		t.Fatalf("wrong ref: %+v", ref)
	}
	patched := get(t, c, ApplicationGVR, app.GetName())
	spec, err := decodeSpec(patched, false)
	if err != nil || spec.Image != "" || spec.ReleaseRef == nil || *spec.ReleaseRef != ref || spec.Port != 8080 || spec.replicas() != 2 {
		t.Fatalf("promote overwrote unrelated spec or didn't atomically switch image: %+v, %v", spec, err)
	}
	var patches int
	for _, a := range client.Actions() {
		if action, ok := a.(ktesting.PatchAction); ok {
			patches++
			var patch map[string]any
			if err := json.Unmarshal(action.GetPatch(), &patch); err != nil {
				t.Fatal(err)
			}
			if action.GetPatchType() != types.MergePatchType || action.GetResource() != ApplicationGVR ||
				patch["metadata"].(map[string]any)["resourceVersion"] != "42" || patch["spec"].(map[string]any)["image"] != nil {
				t.Fatalf("unsafe promotion patch: %s", action.GetPatch())
			}
		}
	}
	if patches != 1 {
		t.Fatalf("expected one atomic patch, got %d", patches)
	}
	client.ClearActions()
	if _, err := PromoteRelease(ctx, client, app.GetNamespace(), app.GetName(), release.GetName()); err != nil {
		t.Fatal(err)
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" {
			t.Fatalf("unchanged promotion performed a write: %s", a.GetVerb())
		}
	}
}

func TestNativeReleasePromotePropagatesConcurrentConflict(t *testing.T) {
	release := testRelease("v1", "release-uid", "a")
	app := testApp()
	app.SetResourceVersion("42")
	client := testClient(release, app)
	calls := 0
	client.PrependReactor("patch", "applications", func(a ktesting.Action) (bool, runtime.Object, error) {
		calls++
		return true, nil, apierrors.NewConflict(ApplicationGVR.GroupResource(), app.GetName(), errors.New("concurrent edit"))
	})
	_, err := PromoteRelease(context.Background(), client, app.GetNamespace(), app.GetName(), release.GetName())
	if !apierrors.IsConflict(err) || calls != 1 {
		t.Fatalf("must not retry or ignore conflict: calls=%d err=%v", calls, err)
	}
	current, err := client.Resource(ApplicationGVR).Namespace(app.GetNamespace()).Get(context.Background(), app.GetName(), metav1.GetOptions{})
	if err != nil || stringField(current.Object, "spec", "image") == "" {
		t.Fatalf("failed promotion modified Application: %v", err)
	}
}

func TestNativeReleaseExportAllPagination(t *testing.T) {
	var out bytes.Buffer
	first, second := testRelease("first", "uid-a", "a"), testRelease("second", "uid-b", "b")
	first.SetAnnotations(map[string]string{"private": "do-not-export"})
	client := testClient(first, second)
	calls := 0
	client.PrependReactor("list", "releases", func(action ktesting.Action) (bool, runtime.Object, error) {
		calls++
		l := &unstructured.UnstructuredList{}
		l.SetResourceVersion("42")
		if calls == 1 {
			l.Items = []unstructured.Unstructured{*first}
			l.SetContinue("page-two")
		} else {
			l.Items = []unstructured.Unstructured{*second}
		}
		return true, l, nil
	})
	if err := ExportReleases(context.Background(), client, "cluster-one", first.GetNamespace(), 2, &out); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("expected two pages, got %d", calls)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || strings.Contains(out.String(), "do-not-export") {
		t.Fatalf("invalid archive: %s", out.String())
	}
	for i, want := range []string{"first", "second"} {
		var record ReleaseRecord
		if err := json.Unmarshal([]byte(lines[i]), &record); err != nil || record.Name != want || record.Cluster != "cluster-one" {
			t.Fatalf("unexpected record %+v %v", record, err)
		}
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "list" || action.GetResource() != ReleaseGVR || action.GetNamespace() != first.GetNamespace() {
			t.Fatalf("unexpected action %+v", action)
		}
	}
}

func TestNativeReleaseExportAllBoundAndPaginationError(t *testing.T) {
	first, second := testRelease("first", "uid-a", "a"), testRelease("second", "uid-b", "b")
	client := testClient(first, second)
	var out bytes.Buffer
	if err := ExportReleases(context.Background(), client, "cluster-one", first.GetNamespace(), 1, &out); err == nil || !strings.Contains(err.Error(), "exceeds max records") {
		t.Fatalf("expected limit error, got %v", err)
	}
	if len(strings.Split(strings.TrimSpace(out.String()), "\n")) != 1 {
		t.Fatal("record cap not enforced")
	}
	client = testClient(first)
	calls := 0
	client.PrependReactor("list", "releases", func(ktesting.Action) (bool, runtime.Object, error) {
		calls++
		if calls == 2 {
			return true, nil, apierrors.NewResourceExpired("continue token expired")
		}
		l := &unstructured.UnstructuredList{Items: []unstructured.Unstructured{*first}}
		l.SetContinue("next")
		l.SetResourceVersion("42")
		return true, l, nil
	})
	out.Reset()
	if err := ExportReleases(context.Background(), client, "cluster-one", first.GetNamespace(), 10, &out); !apierrors.IsResourceExpired(err) || calls != 2 {
		t.Fatalf("expired snapshot retried or ignored: %v calls=%d", err, calls)
	}
}

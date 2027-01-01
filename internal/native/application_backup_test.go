package native

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

func TestApplicationBackupAndSuspendedRestore(t *testing.T) {
	ctx := context.Background()
	rel := testRelease("v1", "source-release", "a")
	app := testApp()
	app.SetResourceVersion("10")
	app.SetAnnotations(map[string]string{"private-metadata": "DO-NOT-EXPORT"})
	referenceRelease(t, app, rel)
	if err := unstructured.SetNestedStringSlice(app.Object, []string{"secret-ref"}, "spec", "secretRefs"); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedMap(app.Object, map[string]any{"gatewayName": "public", "hostnames": []any{"web.example.com"}}, "spec", "route"); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedMap(app.Object, map[string]any{"minReplicas": int64(2), "maxReplicas": int64(5), "targetCPU": int64(70)}, "spec", "scaling"); err != nil {
		t.Fatal(err)
	}
	target := rel.DeepCopy()
	target.SetName("restored-release")
	target.SetNamespace("recovery")
	target.SetUID("target-release")
	ns := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "recovery", "uid": "ns-uid", "labels": map[string]any{"pod-security.kubernetes.io/enforce": "restricted"}}}}
	client := testClient(app, rel, target, ns)
	backup, err := ExportApplicationBackup(ctx, client, "source-cluster", app.GetNamespace(), app.GetName())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(backup)
	if err != nil || strings.Contains(string(raw), "DO-NOT-EXPORT") || backup.Release == nil || backup.Spec.Route == nil || backup.Spec.Scaling == nil {
		t.Fatalf("invalid backup: %s, %v", raw, err)
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" || (a.GetResource() != ReleaseGVR && a.GetResource() != ApplicationGVR) {
			t.Fatal("backup touched unrelated resources")
		}
	}
	var restored *unstructured.Unstructured
	client.PrependReactor("create", "applications", func(a ktesting.Action) (bool, runtime.Object, error) {
		create := a.(ktesting.CreateActionImpl)
		if len(create.GetCreateOptions().DryRun) != 1 || create.GetCreateOptions().DryRun[0] != metav1.DryRunAll {
			t.Fatal("staging must be a dry-run by default")
		}
		restored = create.GetObject().(*unstructured.Unstructured).DeepCopy()
		return true, restored, nil
	})
	o := BackupRestoreOptions{Namespace: "recovery", Name: "web-recovered", SourceUID: app.GetUID(), Release: ReleaseRef{Name: target.GetName(), UID: target.GetUID()}}
	result, err := StageBackupApplication(ctx, client, backup, o)
	if err != nil || !result.DryRun || !result.Staged || restored == nil {
		t.Fatalf("stage failed: %+v, %v", result, err)
	}
	restored.SetUID("new-app-uid")
	spec, err := decodeSpec(restored, true)
	if err != nil || spec.replicas() != 0 || spec.Scaling != nil || spec.Route != nil || spec.ReleaseRef == nil ||
		*spec.ReleaseRef != o.Release || len(spec.SecretRefs) != 1 || spec.SecretRefs[0] != "secret-ref" {
		t.Fatalf("staging failed closed: %+v, %v", spec, err)
	}
	o.Release.UID = "wrong"
	if _, err := StageBackupApplication(ctx, client, backup, o); err == nil {
		t.Fatal("staging accepted mismatched target Release")
	}
	o.Release.UID = target.GetUID()
	o.SourceUID = "wrong"
	if _, err := StageBackupApplication(ctx, client, backup, o); err == nil {
		t.Fatal("staging accepted mismatched source UID")
	}
	o.SourceUID = app.GetUID()
	backup.Spec.ReleaseRef.UID = "wrong"
	if _, err := StageBackupApplication(ctx, client, backup, o); err == nil {
		t.Fatal("invalid archive identity accepted")
	}
}

func TestApplicationBackupReleaseCreateOnlyAndDigestRequired(t *testing.T) {
	ctx := context.Background()
	app := testApp()
	app.SetResourceVersion("15")
	client := testClient(app)
	if _, err := ExportApplicationBackup(ctx, client, "src", app.GetNamespace(), app.GetName()); err == nil {
		t.Fatal("mutable tag backup accepted")
	}
	image := "registry.example.com/web@sha256:" + strings.Repeat("a", 64)
	backup := ApplicationBackup{Format: applicationBackupFormat, Cluster: "src", Namespace: "src", Name: "web", UID: "source-uid", Spec: Spec{Kind: "worker", Image: image}}
	o := BackupRestoreOptions{Namespace: "recovery", Name: "restored-release", SourceUID: backup.UID, Apply: true}
	result, err := RestoreBackupRelease(ctx, client, backup, o)
	if err != nil || result.DryRun {
		t.Fatalf("restore creation: %+v, %v", result, err)
	}
	restored, err := client.Resource(ReleaseGVR).Namespace(o.Namespace).Get(ctx, o.Name, metav1.GetOptions{})
	if err != nil || stringField(restored.Object, "spec", "image") != image {
		t.Fatalf("restore lost pinned image: %v", err)
	}
	if _, err := RestoreBackupRelease(ctx, client, backup, o); err == nil {
		t.Fatal("restore silently overwrote existing release")
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "create" {
			t.Fatal("restore is not create-only")
		}
	}
}

func TestStageBackupCronAlwaysSuspended(t *testing.T) {
	ctx := context.Background()
	target := testRelease("v1", "restored", "a")
	ns := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "test-apps", "uid": "ns-uid", "labels": map[string]any{"pod-security.kubernetes.io/enforce": "restricted"}}}}
	client := testClient(target, ns)
	b := ApplicationBackup{Format: applicationBackupFormat, Cluster: "source", Namespace: "origin", Name: "cron", UID: "source-app",
		Spec: Spec{Kind: "cron", Image: stringField(target.Object, "spec", "image"), Cron: &CronSpec{Schedule: "*/5 * * * *"}}}
	o := BackupRestoreOptions{Namespace: "test-apps", Name: "restored-cron", SourceUID: b.UID, Release: ReleaseRef{Name: target.GetName(), UID: target.GetUID()}, Apply: true}
	if _, err := StageBackupApplication(ctx, client, b, o); err != nil {
		t.Fatal(err)
	}
	app, err := client.Resource(ApplicationGVR).Namespace(o.Namespace).Get(ctx, o.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	suspended, _, _ := unstructured.NestedBool(app.Object, "spec", "cron", "suspended")
	if !suspended || b.Spec.Cron.Suspended {
		t.Fatal("cron should be staged suspended without mutating backup")
	}
}

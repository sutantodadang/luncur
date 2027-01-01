//go:build e2e

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"
)

// Tests actual CRD validation, API defaulting, server-side apply, native
// rollout status, watch-based repair and resume after process cancellation.
// The test uses only a disposable namespace and refuses to change a preexisting CRD.
func TestNativeOperatorRoundTrip(t *testing.T) {
	cfgPath := os.Getenv("KUBECONFIG")
	if cfgPath == "" {
		t.Skip("KUBECONFIG not set")
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	crds := client.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"})
	for _, file := range []string{"application-crd.yaml", "release-crd.yaml"} {
		raw, err := os.ReadFile(filepath.Join("..", "deploy", "native", file))
		if err != nil {
			t.Fatal(err)
		}
		var crd unstructured.Unstructured
		if err = yaml.Unmarshal(raw, &crd.Object); err != nil {
			t.Fatal(err)
		}
		if _, err = crds.Create(ctx, &crd, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		} else if err == nil {
			t.Cleanup(func() {
				cleanup, c := context.WithTimeout(context.Background(), 30*time.Second)
				defer c()
				_ = crds.Delete(cleanup, crd.GetName(), metav1.DeleteOptions{})
			})
		}
	}
	namespaces := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"})
	ns := "native-e2e-" + string(uuid.NewUUID())[:8]
	if _, err = namespaces.Create(ctx, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns, "labels": map[string]any{"pod-security.kubernetes.io/enforce": "restricted"}}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		_ = namespaces.Delete(cleanup, ns, metav1.DeleteOptions{})
	})
	apps := client.Resource(native.ApplicationGVR).Namespace(ns)
	releases := client.Resource(native.ReleaseGVR).Namespace(ns)
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		_, appErr := apps.List(ctx, metav1.ListOptions{})
		_, releaseErr := releases.List(ctx, metav1.ListOptions{})
		return appErr == nil && releaseErr == nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Run("tenant-policy", func(t *testing.T) { exerciseNativeTenant(t, cfg) })
	t.Run("legacy-migration", func(t *testing.T) { exerciseNativeMigration(t, cfg, client) })
	start := func() func() {
		t.Helper()
		c, e := native.New(client, ns, false, 2)
		if e != nil {
			t.Fatal(e)
		}
		runCtx, halt := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- c.Run(runCtx) }()
		return func() {
			halt()
			select {
			case e := <-done:
				if e != nil {
					t.Error(e)
				}
			case <-time.After(10 * time.Second):
				t.Error("operator did not stop")
			}
		}
	}
	t.Run("release-admission", func(t *testing.T) { exerciseNativeReleasePolicy(t, cfg, client) })
	stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	app := &unstructured.Unstructured{Object: map[string]any{"apiVersion": native.APIVersion, "kind": native.Kind, "metadata": map[string]any{"name": "web", "namespace": ns}, "spec": map[string]any{"image": "nginxinc/nginx-unprivileged:1.28-alpine", "port": int64(8080)}}}
	if _, err = apps.Create(ctx, app, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	awaitReady := func(want int64) {
		t.Helper()
		if err := wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
			obj, e := apps.Get(ctx, "web", metav1.GetOptions{})
			if e != nil {
				return false, e
			}
			phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
			n, _, _ := unstructured.NestedInt64(obj.Object, "status", "availableReplicas")
			g, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
			return phase == "Ready" && n == want && g == obj.GetGeneration(), nil
		}); err != nil {
			obj, _ := apps.Get(context.Background(), "web", metav1.GetOptions{})
			t.Fatalf("not ready: %v, object=%v", err, obj)
		}
	}
	awaitReady(1)
	dashboard := startDashboard(t, ctx, client, ns)
	dashboard.await(t, "applications", "web", "Ready", 1)
	dashboard.await(t, "deployments", "native-web", "Ready", 1)
	exerciseNativeDashboardTeam(t, ctx, cfg, client, ns)
	services := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "services"}).Namespace(ns)
	old, err := services.Get(ctx, "native-web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = services.Delete(ctx, "native-web", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		obj, e := services.Get(ctx, "native-web", metav1.GetOptions{})
		return e == nil && obj.GetUID() != old.GetUID(), nil
	}); err != nil {
		t.Fatal("service was not recreated", err)
	}
	stop()
	stop = nil // mutate desired state while controller is offline
	// A separate field manager must retain its fields through our first SSA update.
	deployments := client.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}).Namespace(ns)
	if _, err = deployments.Patch(ctx, "native-web", types.MergePatchType, []byte(`{"metadata":{"labels":{"external.example.com/keep":"yes"}}}`), metav1.PatchOptions{FieldManager: "native-e2e-external"}); err != nil {
		t.Fatal(err)
	}
	app, err = apps.Get(ctx, "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = unstructured.SetNestedField(app.Object, int64(2), "spec", "replicas"); err != nil {
		t.Fatal(err)
	}
	if _, err = apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	stop = start()
	awaitReady(2)
	budgets := client.Resource(schema.GroupVersionResource{Group: "policy", Version: "v1", Resource: "poddisruptionbudgets"}).Namespace(ns)
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		b, e := budgets.Get(ctx, "native-web", metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		max, _, _ := unstructured.NestedInt64(b.Object, "spec", "maxUnavailable")
		owner := metav1.GetControllerOf(b)
		return max == 1 && owner != nil && owner.UID == app.GetUID(), nil
	}); err != nil {
		t.Fatal("owned PDB was not created", err)
	}
	dashboard.await(t, "applications", "web", "Ready", 2)
	dashboard.await(t, "deployments", "native-web", "Ready", 2)
	dep, err := deployments.Get(ctx, "native-web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dep.GetLabels()["external.example.com/keep"] != "yes" {
		t.Fatal("operator removed the external manager's label")
	}
	for _, entry := range dep.GetManagedFields() {
		if entry.Manager == "luncur-native" && entry.Operation == metav1.ManagedFieldsOperationUpdate && entry.Subresource == "" {
			t.Fatal("operator retained conflicting create-time field ownership")
		}
	}
	exerciseNativeReleases(t, ctx, client, ns, apps, releases, deployments)
	stop()
	stop = nil
	t.Run("replica-failover", func(t *testing.T) { exerciseNativeReplicaFailover(t, cfgPath, cfg, client) })
}

// Keep these Applications scaled to zero: exercise actual CRD admission,
// immutable digests, SSA promotion/rollback and watch-driven deletion without
// relying on a new external image pull or altering the running web fixture.
func exerciseNativeReleases(t *testing.T, ctx context.Context, client dynamic.Interface, ns string, apps, releases, deployments dynamic.ResourceInterface) {
	t.Helper()
	image := func(hex string) string { return "registry.example.com/demo@sha256:" + strings.Repeat(hex, 64) }
	makeRelease := func(name, img string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": native.APIVersion, "kind": native.ReleaseKind,
			"metadata": map[string]any{"namespace": ns, "name": name},
			"spec":     map[string]any{"image": img},
		}}
	}
	if _, err := releases.Create(ctx, makeRelease("bad-tag", "demo:latest"), metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("expected mutable tag rejected, got %v", err)
	}
	a, err := releases.Create(ctx, makeRelease("version-a", image("a")), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Native manual Jobs use the real API admission and require a matching
	// immutable Release. The dry-run must not leave a Job behind.
	jobOptions := native.ManualJobOptions{
		Namespace: ns, Name: "manual-run", Release: native.ReleaseRef{Name: a.GetName(), UID: a.GetUID()},
		ActiveDeadlineSeconds: 1, TTLSeconds: 3600,
	}
	jobResource := client.Resource(schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}).Namespace(ns)
	result, err := native.RunManualJob(ctx, client, jobOptions)
	if err != nil || !result.DryRun {
		t.Fatalf("manual Job server dry-run: %+v, %v", result, err)
	}
	if _, err := jobResource.Get(ctx, jobOptions.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("dry-run persisted a Job: %v", err)
	}
	// Use a synthetic image and one-second deadline; we only validate Job
	// admission/creation and collision safety, not execution of that image.
	jobOptions.Apply = true
	result, err = native.RunManualJob(ctx, client, jobOptions)
	if err != nil || result.DryRun || result.UID == "" {
		t.Fatalf("manual Job create: %+v, %v", result, err)
	}
	if _, err := native.RunManualJob(ctx, client, jobOptions); !apierrors.IsAlreadyExists(err) {
		t.Fatalf("manual Job collision should fail: %v", err)
	}
	if err := jobResource.Delete(ctx, jobOptions.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}

	b, err := releases.Create(ctx, makeRelease("version-b", image("b")), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	modified := b.DeepCopy()
	_ = unstructured.SetNestedField(modified.Object, image("c"), "spec", "image")
	if _, err = releases.Update(ctx, modified, metav1.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("expected immutable Release rejected, got %v", err)
	}
	ref := func(r *unstructured.Unstructured) map[string]any {
		return map[string]any{"name": r.GetName(), "uid": string(r.GetUID())}
	}
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.Kind,
		"metadata": map[string]any{"namespace": ns, "name": "release-demo"},
		"spec":     map[string]any{"kind": "worker", "replicas": int64(0), "releaseRef": ref(a)},
	}}
	invalid := app.DeepCopy()
	_ = unstructured.SetNestedField(invalid.Object, image("a"), "spec", "image")
	if _, err = apps.Create(ctx, invalid, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("expected exactly-one validation, got %v", err)
	}
	if _, err = apps.Create(ctx, app, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	await := func(phase, reason, resolved string, releaseUID types.UID) {
		t.Helper()
		limit, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if err := wait.PollUntilContextCancel(limit, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
			obj, err := apps.Get(ctx, "release-demo", metav1.GetOptions{})
			if err != nil {
				return false, err
			}
			gotPhase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
			gotImage, _, _ := unstructured.NestedString(obj.Object, "status", "resolvedImage")
			gotUID, _, _ := unstructured.NestedString(obj.Object, "status", "releaseRef", "uid")
			generation, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
			conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
			return gotPhase == phase && gotImage == resolved && gotUID == string(releaseUID) &&
				generation == obj.GetGeneration() && len(conditions) == 1 &&
				conditions[0].(map[string]any)["reason"] == reason, nil
		}); err != nil {
			t.Fatalf("waiting for release phase %s/%s: %v", phase, reason, err)
		}
	}
	assertImage := func(want string) {
		t.Helper()
		dep, err := deployments.Get(ctx, "native-release-demo", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		containers, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "containers")
		actualReplicas, _, _ := unstructured.NestedInt64(dep.Object, "spec", "replicas")
		if containers[0].(map[string]any)["image"] != want || actualReplicas != 0 {
			t.Fatalf("deployment image/replica count differs from suspended release %s", want)
		}
	}
	promote := func(r *unstructured.Unstructured) {
		t.Helper()
		ref, err := native.PromoteRelease(ctx, client, ns, "release-demo", r.GetName())
		if err != nil || ref.UID != r.GetUID() {
			t.Fatalf("promotion failed: ref=%+v err=%v", ref, err)
		}
	}
	await("Suspended", "ScaledToZero", image("a"), a.GetUID())
	assertImage(image("a"))
	// Back up declarative metadata and restore it under newly allocated UIDs.
	// The actual API rejects collisions; staging must create no running Pods.
	backup, err := native.ExportApplicationBackup(ctx, client, "e2e-cluster", ns, "release-demo")
	if err != nil {
		t.Fatal(err)
	}
	restore := native.BackupRestoreOptions{Namespace: ns, Name: "restored-version-a", SourceUID: backup.UID}
	if result, err := native.RestoreBackupRelease(ctx, client, backup, restore); err != nil || !result.DryRun {
		t.Fatalf("release restore dry-run: %+v, %v", result, err)
	}
	if _, err := releases.Get(ctx, restore.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("release dry-run persisted resource: %v", err)
	}
	restore.Apply = true
	restored, err := native.RestoreBackupRelease(ctx, client, backup, restore)
	if err != nil || restored.Release == nil || restored.UID == "" || restored.UID == a.GetUID() {
		t.Fatalf("release metadata restore: %+v, %v", restored, err)
	}
	stage := native.BackupRestoreOptions{Namespace: ns, Name: "restored-app", SourceUID: backup.UID, Release: *restored.Release}
	if result, err := native.StageBackupApplication(ctx, client, backup, stage); err != nil || !result.DryRun || !result.Staged {
		t.Fatalf("application restore dry-run: %+v, %v", result, err)
	}
	stage.Apply = true
	staged, err := native.StageBackupApplication(ctx, client, backup, stage)
	if err != nil || staged.UID == "" || staged.UID == backup.UID || !staged.Staged {
		t.Fatalf("restore staged app: %+v, %v", staged, err)
	}
	if err := wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		obj, err := apps.Get(ctx, stage.Name, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		gotUID, _, _ := unstructured.NestedString(obj.Object, "status", "releaseRef", "uid")
		replicas, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		dep, err := deployments.Get(ctx, "native-"+stage.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		current, _, _ := unstructured.NestedInt64(dep.Object, "spec", "replicas")
		return phase == "Suspended" && gotUID == string(restored.UID) && found && replicas == 0 && current == 0, nil
	}); err != nil {
		t.Fatalf("restored Application did not converge suspended: %v", err)
	}
	promote(b)
	await("Suspended", "ScaledToZero", image("b"), b.GetUID())
	assertImage(image("b"))
	if err = releases.Delete(ctx, b.GetName(), metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	await("Failed", "ReleaseNotFound", "", "")
	assertImage(image("b"))
	if _, err = releases.Create(ctx, makeRelease(b.GetName(), image("c")), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	await("Failed", "ReleaseUIDMismatch", "", "")
	assertImage(image("b"))
	promote(a)
	await("Suspended", "ScaledToZero", image("a"), a.GetUID())
	assertImage(image("a"))
}

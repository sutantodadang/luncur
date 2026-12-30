//go:build e2e

package e2e

import (
	"context"
	"os"
	"path/filepath"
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
	raw, err := os.ReadFile(filepath.Join("..", "deploy", "native", "application-crd.yaml"))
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
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		_, e := apps.List(ctx, metav1.ListOptions{})
		return e == nil, nil
	}); err != nil {
		t.Fatal(err)
	}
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
}

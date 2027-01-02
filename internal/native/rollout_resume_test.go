package native

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func ownedStableDeployment(app *unstructured.Unstructured, image string) *unstructured.Unstructured {
	sel := labels(app)
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{
			"name": childName(app), "namespace": app.GetNamespace(), "uid": "stable-uid", "generation": int64(0),
			"labels":          labels(app),
			"ownerReferences": []any{map[string]any{"apiVersion": APIVersion, "kind": Kind, "name": app.GetName(), "uid": string(app.GetUID()), "controller": true}},
		},
		"spec": map[string]any{
			"replicas": int64(1), "selector": map[string]any{"matchLabels": sel},
			"template": map[string]any{"metadata": map[string]any{"labels": sel}, "spec": map[string]any{"containers": []any{map[string]any{"name": "app", "image": image}}}},
		},
	}}
}

func TestNativeRolloutResume(t *testing.T) {
	app := testApp()
	app.SetName("rollout-demo")
	app.SetUID("app-uid")
	app.SetNamespace("test-apps")
	_ = unstructured.SetNestedField(app.Object, int64(1), "metadata", "generation")
	_ = unstructured.SetNestedMap(app.Object, map[string]any{
		"image": "nginxinc/nginx-unprivileged:2", "kind": "web", "port": int64(8080), "replicas": int64(1),
		"route":   map[string]any{"gatewayName": "public", "hostnames": []any{"demo.example.com"}},
		"rollout": map[string]any{"strategy": "canary", "steps": []any{int64(25), int64(50), int64(100)}, "intervalSeconds": int64(0)},
	}, "spec")
	stable := ownedStableDeployment(app, "nginxinc/nginx-unprivileged:1")
	client := testClient(app, stable)
	client.PrependReactor("patch", "*", func(action ktesting.Action) (bool, runtime.Object, error) {
		pa, ok := action.(ktesting.PatchAction)
		if !ok || pa.GetPatchType() != types.ApplyPatchType {
			return false, nil, nil
		}
		var obj unstructured.Unstructured
		if err := json.Unmarshal(pa.GetPatch(), &obj); err != nil {
			return true, nil, err
		}
		gvr := action.GetResource()
		ns := action.GetNamespace()
		if existing, err := client.Tracker().Get(gvr, ns, pa.GetName()); err == nil {
			if meta, ok := existing.(metav1.Object); ok {
				obj.SetUID(meta.GetUID())
				obj.SetResourceVersion(meta.GetResourceVersion())
				obj.SetGeneration(meta.GetGeneration())
			}
			if ex, ok := existing.(*unstructured.Unstructured); ok {
				if status, found, _ := unstructured.NestedMap(ex.Object, "status"); found && obj.Object["status"] == nil {
					obj.Object["status"] = status
				}
			}
		}
		if err := client.Tracker().Update(gvr, &obj, ns); err != nil {
			return true, nil, err
		}
		return true, &obj, nil
	})
	var failNext atomic.Bool
	client.PrependReactor("update", "applications", func(action ktesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() == "status" && failNext.Swap(false) {
			return true, nil, errors.New("interrupted status update")
		}
		return false, nil, nil
	})
	c := testController(t, client, true)
	ctx := context.Background()
	readyDeploy := func(name string) {
		t.Helper()
		r := client.Resource(deploymentGVR).Namespace("test-apps")
		obj, err := r.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment %s: %v", name, err)
		}
		obj = obj.DeepCopy()
		obj.Object["status"] = map[string]any{"observedGeneration": int64(0), "replicas": int64(1), "updatedReplicas": int64(1), "availableReplicas": int64(1), "readyReplicas": int64(1)}
		if _, err := r.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
			t.Fatalf("mark deployment %s ready: %v", name, err)
		}
	}
	readyRoute := func() {
		t.Helper()
		r := client.Resource(routeGVR).Namespace("test-apps")
		obj, err := r.Get(ctx, childName(app), metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get route: %v", err)
		}
		obj = obj.DeepCopy()
		obj.Object["status"] = map[string]any{"parents": []any{map[string]any{
			"parentRef": map[string]any{"name": "public"},
			"conditions": []any{
				map[string]any{"type": "Accepted", "status": "True", "observedGeneration": obj.GetGeneration()},
				map[string]any{"type": "ResolvedRefs", "status": "True", "observedGeneration": obj.GetGeneration()},
			},
		}}}
		if _, err := r.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
			t.Fatalf("mark route ready: %v", err)
		}
	}
	weightOf := func() int {
		t.Helper()
		backends := routeBackends(t, client, app)
		if len(backends) == 1 {
			return 100
		}
		total := 0
		for _, raw := range backends {
			m := raw.(map[string]any)
			if m["name"] == candidateName(app) {
				w, _ := m["weight"].(int64)
				total += int(w)
			}
		}
		return total
	}
	deploymentCount := func(name string) int {
		t.Helper()
		_, err := client.Resource(deploymentGVR).Namespace("test-apps").Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return 1
	}
	rolloutStatus := func() map[string]any {
		t.Helper()
		obj, err := client.Resource(ApplicationGVR).Namespace("test-apps").Get(ctx, app.GetName(), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		m, _, _ := unstructured.NestedMap(obj.Object, "status", "rollout")
		return m
	}

	// 1. Interrupt after candidate children are applied but before status update.
	failNext.Store(true)
	if err := c.reconcile(ctx, app.GetName()); err == nil {
		t.Fatal("expected interrupted status update")
	} else if err.Error() != "interrupted status update" {
		t.Fatalf("unexpected first reconcile error: %v", err)
	}
	if deploymentCount(candidateName(app)) != 1 {
		t.Fatal("candidate Deployment was not created once")
	}
	if got := deploymentImage(mustGet(t, client, deploymentGVR, childName(app))); got != "nginxinc/nginx-unprivileged:1" {
		t.Fatalf("stable image changed before promotion: %q", got)
	}
	readyDeploy(candidateName(app))
	readyRoute()

	// 2. Resume; status advances first step after effects.
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	if got := rolloutInt(rolloutStatus(), "step"); got != 1 || weightOf() != 50 {
		t.Logf("rollout=%+v weight=%d candidate=%+v route=%+v", rolloutStatus(), weightOf(), mustGet(t, client, deploymentGVR, candidateName(app)).Object["status"], mustGet(t, client, routeGVR, childName(app)).Object["status"])
		t.Fatalf("step/weight = %d/%d, want 1/50", got, weightOf())
	}
	if deploymentCount(candidateName(app)) != 1 {
		t.Fatal("duplicate candidate Deployment")
	}

	// 3. Interrupt after advancing to final weight before status update.
	failNext.Store(true)
	if err := c.reconcile(ctx, app.GetName()); err == nil {
		t.Fatal("expected interrupted status update at final step")
	} else if err.Error() != "interrupted status update" {
		t.Fatalf("unexpected final-step error: %v", err)
	}
	if weightOf() != 100 {
		t.Fatalf("route weight = %d, want 100 applied before interrupted status", weightOf())
	}
	if deploymentCount(candidateName(app)) != 1 {
		t.Fatal("candidate removed too early")
	}
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	if got := rolloutInt(rolloutStatus(), "step"); got != 2 || weightOf() != 100 {
		t.Fatalf("resumed final step = %d weight=%d", got, weightOf())
	}

	// 4. Interrupt after stable promotion effect before status update.
	failNext.Store(true)
	if err := c.reconcile(ctx, app.GetName()); err == nil {
		t.Fatal("expected interrupted promotion status update")
	}
	if got := deploymentImage(mustGet(t, client, deploymentGVR, childName(app))); got != "nginxinc/nginx-unprivileged:2" {
		t.Fatalf("stable promotion not applied before interruption: %q", got)
	}
	if deploymentCount(candidateName(app)) != 1 {
		t.Fatal("candidate deleted before stable became ready")
	}
	readyDeploy(childName(app))

	// 5. Resume promotion: restore stable traffic before candidate deletion.
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	st := rolloutStatus()
	if st["phase"] != "Done" {
		t.Fatalf("rollout phase = %v", st["phase"])
	}
	if deploymentCount(candidateName(app)) != 0 {
		t.Fatal("candidate Deployment remained after completion")
	}
	if backends := routeBackends(t, client, app); len(backends) != 1 || weightOf() != 100 {
		t.Fatalf("stable route not restored before candidate deletion: backends=%v", backends)
	}
	// A later reconcile must be idempotent and must not recreate duplicates.
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	if deploymentCount(candidateName(app)) != 0 {
		t.Fatal("completed rollout recreated candidate")
	}
}

func mustGet(t *testing.T, client *dynamicfake.FakeDynamicClient, gvr schema.GroupVersionResource, name string) *unstructured.Unstructured {
	t.Helper()
	obj, err := client.Resource(gvr).Namespace("test-apps").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get %s/%s: %v", gvr.Resource, name, err)
	}
	return obj
}

func routeBackends(t *testing.T, client *dynamicfake.FakeDynamicClient, app *unstructured.Unstructured) []any {
	t.Helper()
	obj := mustGet(t, client, routeGVR, childName(app))
	rules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
	if len(rules) == 0 {
		return nil
	}
	rule, _ := rules[0].(map[string]any)
	refs, _, _ := unstructured.NestedSlice(rule, "backendRefs")
	return refs
}

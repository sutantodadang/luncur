package native

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ktesting "k8s.io/client-go/testing"
)

func TestRolloutCandidateSafetyAndTerminalAbort(t *testing.T) {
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
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	for _, ref := range routeBackends(t, client, app) {
		m := ref.(map[string]any)
		if m["name"] == candidateName(app) && m["weight"].(int64) > 0 {
			t.Errorf("unready candidate assigned weight %v", m["weight"])
		}
	}
	apps := client.Resource(ApplicationGVR).Namespace("test-apps")
	obj, err := apps.Get(ctx, app.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(obj.Object, "abort", "spec", "rollout", "decision"); err != nil {
		t.Fatal(err)
	}
	if _, err := apps.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := c.reconcile(ctx, app.GetName()); err != nil {
			t.Fatal(err)
		}
		status := rolloutStatusMap(mustGet(t, client, ApplicationGVR, app.GetName()))
		if status["phase"] != "Aborted" {
			t.Fatalf("reconcile %d phase=%v, want Aborted", i, status["phase"])
		}
		if _, err := client.Resource(deploymentGVR).Namespace("test-apps").Get(ctx, candidateName(app), metav1.GetOptions{}); err == nil {
			t.Fatalf("candidate returned after abort on reconcile %d", i)
		}
	}
}

func TestRolloutBlueGreenPromotionDoesNotOscillate(t *testing.T) {
	app := testApp()
	app.SetName("bg-demo")
	app.SetUID("bg-uid")
	app.SetNamespace("test-apps")
	_ = unstructured.SetNestedField(app.Object, int64(1), "metadata", "generation")
	_ = unstructured.SetNestedMap(app.Object, map[string]any{
		"image": "nginx:2", "kind": "web", "port": int64(8080), "replicas": int64(1),
		"rollout": map[string]any{"strategy": "bluegreen", "steps": []any{int64(100)}, "intervalSeconds": int64(60)},
	}, "spec")
	stable := ownedStableDeployment(app, "nginx:1")
	stable.SetGeneration(1)
	stable.Object["status"] = map[string]any{"observedGeneration": int64(1), "replicas": int64(1), "updatedReplicas": int64(1), "availableReplicas": int64(1), "readyReplicas": int64(1)}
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
		gvr, ns := action.GetResource(), action.GetNamespace()
		if existing, err := client.Tracker().Get(gvr, ns, pa.GetName()); err == nil {
			if meta, ok := existing.(metav1.Object); ok {
				obj.SetUID(meta.GetUID())
				obj.SetResourceVersion(meta.GetResourceVersion())
				obj.SetGeneration(meta.GetGeneration())
			}
			if ex, ok := existing.(*unstructured.Unstructured); ok {
				if gvr == deploymentGVR && ex.GetName() == childName(app) && deploymentImage(ex) != deploymentImage(&obj) {
					obj.SetGeneration(ex.GetGeneration() + 1)
				} else if status, found, _ := unstructured.NestedMap(ex.Object, "status"); found && obj.Object["status"] == nil {
					obj.Object["status"] = status
				}
			}
		}
		if err := client.Tracker().Update(gvr, &obj, ns); err != nil {
			return true, nil, err
		}
		return true, &obj, nil
	})
	c := testController(t, client, true)
	ctx := context.Background()
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	markReady := func(name string, generation int64) {
		t.Helper()
		obj := mustGet(t, client, deploymentGVR, name)
		obj = obj.DeepCopy()
		obj.SetGeneration(generation)
		obj.Object["status"] = map[string]any{"observedGeneration": generation, "replicas": int64(1), "updatedReplicas": int64(1), "availableReplicas": int64(1), "readyReplicas": int64(1)}
		if _, err := client.Resource(deploymentGVR).Namespace("test-apps").Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	markReady(candidateName(app), 1)
	for i := 0; i < 2; i++ {
		if err := c.reconcile(ctx, app.GetName()); err != nil {
			t.Fatal(err)
		}
	}
	apps := client.Resource(ApplicationGVR).Namespace("test-apps")
	appObj, err := apps.Get(ctx, app.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(appObj.Object, "promote", "spec", "rollout", "decision"); err != nil {
		t.Fatal(err)
	}
	if _, err := apps.Update(ctx, appObj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	afterPromote := mustGet(t, client, deploymentGVR, childName(app))
	if deploymentImage(afterPromote) != "nginx:2" || afterPromote.GetGeneration() != 2 {
		t.Fatalf("stable promotion = image %q generation %d", deploymentImage(afterPromote), afterPromote.GetGeneration())
	}
	for i := 0; i < 3; i++ {
		if err := c.reconcile(ctx, app.GetName()); err != nil {
			t.Fatal(err)
		}
		obj := mustGet(t, client, deploymentGVR, childName(app))
		if deploymentImage(obj) != "nginx:2" || obj.GetGeneration() != 2 {
			t.Fatalf("reconcile %d rewrote stable: image %q generation %d", i, deploymentImage(obj), obj.GetGeneration())
		}
		if status := rolloutStatusMap(mustGet(t, client, ApplicationGVR, app.GetName())); status["phase"] != "Promoting" {
			t.Fatalf("reconcile %d phase=%v want Promoting while stable unready", i, status["phase"])
		}
	}
	markReady(childName(app), 2)
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	if status := rolloutStatusMap(mustGet(t, client, ApplicationGVR, app.GetName())); status["phase"] != "Done" {
		t.Fatalf("final phase=%v", status["phase"])
	}
	if _, err := client.Resource(deploymentGVR).Namespace("test-apps").Get(ctx, candidateName(app), metav1.GetOptions{}); err == nil {
		t.Fatal("candidate remained after promotion completed")
	}
}

func TestRolloutStaleCandidateCannotAuthorizePromotion(t *testing.T) {
	app := testApp()
	app.SetName("stale-demo")
	app.SetUID("stale-uid")
	app.SetNamespace("test-apps")
	_ = unstructured.SetNestedField(app.Object, int64(1), "metadata", "generation")
	_ = unstructured.SetNestedMap(app.Object, map[string]any{
		"image": "nginx:2", "kind": "web", "port": int64(8080), "replicas": int64(1),
		"rollout": map[string]any{"strategy": "bluegreen", "steps": []any{int64(100)}, "intervalSeconds": int64(60)},
	}, "spec")
	stable := ownedStableDeployment(app, "nginx:1")
	stable.SetGeneration(1)
	stable.Object["status"] = map[string]any{"observedGeneration": int64(1), "replicas": int64(1), "updatedReplicas": int64(1), "availableReplicas": int64(1), "readyReplicas": int64(1)}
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
		gvr, ns := action.GetResource(), action.GetNamespace()
		if existing, err := client.Tracker().Get(gvr, ns, pa.GetName()); err == nil {
			if meta, ok := existing.(metav1.Object); ok {
				obj.SetUID(meta.GetUID())
				obj.SetResourceVersion(meta.GetResourceVersion())
				obj.SetGeneration(meta.GetGeneration())
			}
			if ex, ok := existing.(*unstructured.Unstructured); ok {
				if gvr == deploymentGVR && ex.GetName() == childName(app) && deploymentImage(ex) != deploymentImage(&obj) {
					obj.SetGeneration(ex.GetGeneration() + 1)
				} else if status, found, _ := unstructured.NestedMap(ex.Object, "status"); found && obj.Object["status"] == nil {
					obj.Object["status"] = status
				}
			}
		}
		if err := client.Tracker().Update(gvr, &obj, ns); err != nil {
			return true, nil, err
		}
		return true, &obj, nil
	})
	c := testController(t, client, true)
	ctx := context.Background()
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	markReady := func(name string, generation int64) {
		t.Helper()
		obj := mustGet(t, client, deploymentGVR, name).DeepCopy()
		obj.SetGeneration(generation)
		obj.Object["status"] = map[string]any{"observedGeneration": generation, "replicas": int64(1), "updatedReplicas": int64(1), "availableReplicas": int64(1), "readyReplicas": int64(1)}
		if _, err := client.Resource(deploymentGVR).Namespace("test-apps").Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	markReady(candidateName(app), 1)
	for i := 0; i < 2; i++ {
		if err := c.reconcile(ctx, app.GetName()); err != nil {
			t.Fatal(err)
		}
	}
	apps := client.Resource(ApplicationGVR).Namespace("test-apps")
	appObj, err := apps.Get(ctx, app.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	appObj.SetGeneration(appObj.GetGeneration() + 1)
	if err := unstructured.SetNestedField(appObj.Object, "nginx:3", "spec", "image"); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(appObj.Object, "promote", "spec", "rollout", "decision"); err != nil {
		t.Fatal(err)
	}
	if _, err := apps.Update(ctx, appObj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	if got := deploymentImage(mustGet(t, client, deploymentGVR, childName(app))); got != "nginx:1" {
		t.Fatalf("stale candidate authorized promotion to %s", got)
	}
}

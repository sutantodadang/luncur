package server

import (
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ktesting "k8s.io/client-go/testing"
)

func TestNativeRetirementRejectsRecreatedSource(t *testing.T) {
	f := newNativeTestFixture(t)
	ctx := t.Context()
	seedEligibleNative(t, f)
	ns := f.env.Namespace
	deps := f.cs.AppsV1().Deployments(ns)
	if _, err := deps.Create(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: f.app.Name, Namespace: ns, UID: "original", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	gets := 0
	f.cs.PrependReactor("get", "deployments", func(a ktesting.Action) (bool, runtime.Object, error) {
		if a.(ktesting.GetAction).GetName() != f.app.Name {
			return false, nil, nil
		}
		gets++
		if gets == 2 {
			g := a.GetResource()
			tr := f.cs.Tracker()
			if err := tr.Delete(g, ns, f.app.Name); err != nil {
				return true, nil, err
			}
			if err := tr.Create(g, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: f.app.Name, Namespace: ns, UID: "replacement", ResourceVersion: "2", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"}}}, ns); err != nil {
				return true, nil, err
			}
		}
		return false, nil, nil
	})
	if err := f.s.retireLegacyWorkload(ctx, f.env, f.app); err == nil {
		t.Fatal("expected pending cleanup error on identity drift")
	}
	got, err := deps.Get(ctx, f.app.Name, metav1.GetOptions{})
	if err != nil || got.UID != "replacement" {
		t.Fatalf("replacement lost: %v %v", got, err)
	}
}

func TestNativeRetirementRejectsUnreadyRoute(t *testing.T) {
	f := newNativeTestFixture(t)
	ctx := t.Context()
	seedEligibleNative(t, f)
	f.app.Internal = false
	ns := f.env.Namespace
	ingressGVR := schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}
	if err := f.dyn.Resource(ingressGVR).Namespace(ns).Delete(ctx, f.app.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	routesGVR := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	route := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
		"metadata": map[string]any{"namespace": ns, "name": f.app.Name},
		"status":   map[string]any{"parents": []any{map[string]any{"conditions": []any{map[string]any{"type": "Accepted", "status": "False"}}}}},
	}}
	if _, err := f.dyn.Resource(routesGVR).Namespace(ns).Create(ctx, route, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	deps := f.cs.AppsV1().Deployments(ns)
	if _, err := deps.Create(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: f.app.Name, Namespace: ns, UID: "original", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.retireLegacyWorkload(ctx, f.env, f.app); err == nil {
		t.Fatal("expected pending cleanup error for rejected HTTPRoute")
	}
	if _, err := deps.Get(ctx, f.app.Name, metav1.GetOptions{}); err != nil {
		t.Fatalf("source removed despite rejected HTTPRoute: %v", err)
	}
}

func TestNativeUpsertPreservesGitOpsFieldAndClearsExplicitEmpty(t *testing.T) {
	f := newNativeTestFixture(t)
	ctx := t.Context()
	seedEligibleNative(t, f)
	apps := f.dyn.Resource(native.ApplicationGVR).Namespace(f.env.Namespace)
	obj, err := apps.Get(ctx, f.app.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedStringSlice(obj.Object, []string{"team-config"}, "spec", "configMapRefs"); err != nil {
		t.Fatal(err)
	}
	if _, err := apps.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	updated, err := f.s.upsertNativeApplication(ctx, f.env.Namespace, f.app, native.Spec{Kind: "web", Port: 8080, Image: "nginx:2"})
	if err != nil {
		t.Fatal(err)
	}
	refs, _, _ := unstructured.NestedStringSlice(updated.Object, "spec", "configMapRefs")
	if len(refs) != 1 || refs[0] != "team-config" {
		t.Fatalf("configMapRefs lost after image change: %v", refs)
	}
	cleared, err := f.s.upsertNativeApplication(ctx, f.env.Namespace, f.app, native.Spec{Kind: "web", Port: 8080, Image: "nginx:3", ConfigMapRefs: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	refs, _, _ = unstructured.NestedStringSlice(cleared.Object, "spec", "configMapRefs")
	if len(refs) != 0 {
		t.Fatalf("explicit empty configMapRefs did not clear: %v", refs)
	}
}

func TestNativeRetirementPreservesSeparatelyRegisteredCanarySibling(t *testing.T) {
	f := newNativeTestFixture(t)
	ctx := t.Context()
	seedEligibleNative(t, f)
	f.app.Internal = true
	sibling, err := f.st.CreateAppInEnv(f.env.ID, canaryName(f.app.Name), 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	deps := f.cs.AppsV1().Deployments(f.env.Namespace)
	for _, name := range []string{f.app.Name, sibling.Name} {
		if _, err := deps.Create(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: f.env.Namespace, UID: types.UID(name + "-uid"), ResourceVersion: "1",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur", "app.kubernetes.io/name": name},
		}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.retireLegacyWorkload(ctx, f.env, f.app); err == nil {
		t.Fatal("expected ambiguous sibling canary cleanup to fail closed")
	}
	if _, err := deps.Get(ctx, sibling.Name, metav1.GetOptions{}); err != nil {
		t.Fatalf("sibling application Deployment removed: %v", err)
	}
}

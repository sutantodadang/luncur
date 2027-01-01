package nativemigration

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func routeFixture(t *testing.T) (Service, Request, Plan, Status, *fake.FakeDynamicClient, context.Context) {
	t.Helper()
	s, req, kube, dyn := fakeService(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("plan: %+v %v", p, err)
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the server-side activation patch and controller Ready status.
	app, err := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&p.Desired)
	if err != nil {
		t.Fatal(err)
	}
	unstructured.SetNestedMap(app.Object, spec, "spec")
	ann := app.GetAnnotations()
	ann["luncur.dev/migration-staged"] = "false"
	app.SetAnnotations(ann)
	app.SetGeneration(2)
	app.SetResourceVersion("21")
	if _, err = dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	prefix := networkingv1.PathTypePrefix
	ing := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: req.Name, Namespace: req.SourceNamespace, UID: "ingress-uid", ResourceVersion: "60",
			Labels: map[string]string{"app.kubernetes.io/name": req.Name, "app.kubernetes.io/managed-by": "luncur"}},
		Spec: networkingv1.IngressSpec{Rules: []networkingv1.IngressRule{
			{Host: "www.example.com", IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
				Paths: []networkingv1.HTTPIngressPath{{Path: "/", PathType: &prefix, Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: req.Name, Port: networkingv1.ServiceBackendPort{Number: 80}}}}},
			}}},
			{Host: "api.example.com", IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
				Paths: []networkingv1.HTTPIngressPath{{Path: "/", PathType: &prefix, Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: req.Name, Port: networkingv1.ServiceBackendPort{Number: 80}}}}},
			}}},
		}},
	}
	if _, err = kube.NetworkingV1().Ingresses(req.SourceNamespace).Create(ctx, ing, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	gw := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "Gateway",
		"metadata": map[string]any{"name": "public", "namespace": req.TargetNamespace, "uid": "gateway-uid", "resourceVersion": "1"},
	}}
	if _, err = dyn.Resource(gatewayGVR).Namespace(req.TargetNamespace).Create(ctx, gw, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	prependJSONPatch(t, dyn)
	return s, req, p, st, dyn, ctx
}

func prependJSONPatch(t *testing.T, dyn *fake.FakeDynamicClient) {
	t.Helper()
	dyn.PrependReactor("patch", "applications", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchActionImpl)
		if patch.GetPatchType() != types.JSONPatchType {
			return false, nil, nil
		}
		live, err := dyn.Tracker().Get(native.ApplicationGVR, patch.GetNamespace(), patch.GetName())
		if err != nil {
			return true, nil, err
		}
		obj := live.(*unstructured.Unstructured).DeepCopy()
		var ops []struct {
			Op    string          `json:"op"`
			Path  string          `json:"path"`
			Value json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(patch.GetPatch(), &ops); err != nil {
			return true, nil, err
		}
		for _, op := range ops {
			switch op.Path {
			case "/spec":
				var spec map[string]any
				if err := json.Unmarshal(op.Value, &spec); err != nil {
					return true, nil, err
				}
				raw, _ := json.Marshal(map[string]any{"apiVersion": native.APIVersion, "kind": native.Kind, "spec": spec})
				tmp := &unstructured.Unstructured{}
				if err := tmp.UnmarshalJSON(raw); err != nil {
					return true, nil, err
				}
				obj.Object["spec"] = tmp.Object["spec"]
			case "/metadata/annotations/luncur.dev~1migration-deactivated":
				var value string
				if err := json.Unmarshal(op.Value, &value); err != nil {
					return true, nil, err
				}
				ann := obj.GetAnnotations()
				ann[annotationDeactivated] = value
				obj.SetAnnotations(ann)
			case "/metadata/annotations/luncur.dev~1migration-route":
				if op.Op == "remove" {
					ann := obj.GetAnnotations()
					delete(ann, annotationRoute)
					obj.SetAnnotations(ann)
				} else {
					var value string
					if err := json.Unmarshal(op.Value, &value); err != nil {
						return true, nil, err
					}
					ann := obj.GetAnnotations()
					if ann == nil {
						ann = map[string]string{}
					}
					ann[annotationRoute] = value
					obj.SetAnnotations(ann)
				}
			}
		}
		obj.SetGeneration(obj.GetGeneration() + 1)
		obj.SetResourceVersion("22")
		if len(patch.GetPatchOptions().DryRun) > 0 {
			return true, obj, nil
		}
		if err := dyn.Tracker().Update(native.ApplicationGVR, obj, patch.GetNamespace()); err != nil {
			return true, nil, err
		}
		return true, obj, nil
	})
}

func TestRouteCutoverAndRollback(t *testing.T) {
	s, req, p, st, dyn, ctx := routeFixture(t)
	// Not Ready blocks route cutover.
	if _, err := s.CutoverRoute(ctx, p, st.UID, "public", "", true); err == nil {
		t.Fatal("route cutover accepted an unready target")
	}
	app, err := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	app.Object["status"] = map[string]any{"phase": "Ready", "observedGeneration": app.GetGeneration(), "desiredReplicas": int64(2), "availableReplicas": int64(2)}
	if _, err = dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	dry, err := s.CutoverRoute(ctx, p, st.UID, "public", "", true)
	if err != nil || dry.Status.Staged || len(dry.Route.Hostnames) != 2 || dry.Route.Hostnames[0] != "api.example.com" {
		t.Fatalf("dry route cutover: %+v %v", dry, err)
	}
	app, err = dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, _ := unstructured.NestedMap(app.Object, "spec", "route"); found {
		t.Fatal("dry-run route cutover persisted route")
	}
	applied, err := s.CutoverRoute(ctx, p, st.UID, "public", "", false)
	if err != nil || applied.Route.GatewayName != "public" || applied.Status.PlanID != p.ID {
		t.Fatalf("route cutover: %+v %v", applied, err)
	}
	app, err = dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, _ := unstructured.NestedMap(app.Object, "spec", "route"); !found {
		t.Fatal("route cutover did not persist route")
	}
	if app.GetAnnotations()[annotationRoute] == "" {
		t.Fatal("route cutover did not record route digest")
	}
	again, err := s.CutoverRoute(ctx, p, st.UID, "public", "", false)
	if err != nil || !again.Unchanged {
		t.Fatalf("idempotent route cutover: %+v %v", again, err)
	}
	rollbackDry, err := s.RollbackRoute(ctx, p, st.UID, true)
	if err != nil || rollbackDry.Status.Staged {
		t.Fatalf("dry route rollback: %+v %v", rollbackDry, err)
	}
	if _, found, _ := unstructured.NestedMap(app.Object, "spec", "route"); !found {
		t.Fatal("dry-run route rollback changed target")
	}
	if _, err = s.RollbackRoute(ctx, p, st.UID, false); err != nil {
		t.Fatalf("route rollback: %v", err)
	}
	app, err = dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, _ := unstructured.NestedMap(app.Object, "spec", "route"); found {
		t.Fatal("route rollback left route")
	}
	if app.GetAnnotations()[annotationRoute] != "" {
		t.Fatal("route rollback left route digest annotation")
	}
}

func TestRouteCutoverRejectsUnsupportedSource(t *testing.T) {
	s, req, p, st, dyn, ctx := routeFixture(t)
	app, err := s.Dynamic.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	app.Object["status"] = map[string]any{"phase": "Ready", "observedGeneration": app.GetGeneration(), "desiredReplicas": int64(2), "availableReplicas": int64(2)}
	if _, err = s.Dynamic.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	ing, err := s.Kube.NetworkingV1().Ingresses(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	gw, err := dyn.Resource(gatewayGVR).Namespace(req.TargetNamespace).Get(ctx, "public", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = dyn.Resource(gatewayGVR).Namespace(req.TargetNamespace).Delete(ctx, "public", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CutoverRoute(ctx, p, st.UID, "public", "", true); err == nil || !strings.Contains(err.Error(), "Gateway") {
		t.Fatalf("missing gateway accepted: %v", err)
	}
	if _, err = dyn.Resource(gatewayGVR).Namespace(req.TargetNamespace).Create(ctx, gw, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ing.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name = "other"
	if _, err = s.Kube.NetworkingV1().Ingresses(req.SourceNamespace).Update(ctx, ing, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CutoverRoute(ctx, p, st.UID, "public", "", true); err == nil || !strings.Contains(err.Error(), "backend") {
		t.Fatalf("unsupported ingress accepted: %v", err)
	}
}

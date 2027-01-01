package native

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
)

func readinessConditions(g int64, names ...string) []any {
	out := []any{}
	for _, name := range names {
		out = append(out, map[string]any{"type": name, "status": "True", "observedGeneration": g})
	}
	return out
}

func routingFixture(t *testing.T) (map[string]*unstructured.Unstructured, *unstructured.Unstructured) {
	t.Helper()
	app := testApp()
	app.SetResourceVersion("42")
	if err := unstructured.SetNestedMap(app.Object, map[string]any{"gatewayName": "public", "gatewayNamespace": "gateway-system", "hostnames": []any{"demo.example.com"}}, "spec", "route"); err != nil {
		t.Fatal(err)
	}
	app.Object["status"] = map[string]any{"phase": "Ready", "observedGeneration": int64(1), "conditions": readinessConditions(1, "Ready"), "resolvedImage": stringField(app.Object, "spec", "image")}
	spec, err := decodeSpec(app, true)
	if err != nil {
		t.Fatal(err)
	}
	dep := renderDeployment(app, spec)
	dep.SetUID("deployment-uid")
	dep.SetGeneration(2)
	dep.Object["status"] = map[string]any{"observedGeneration": int64(2), "updatedReplicas": int64(2), "replicas": int64(2), "availableReplicas": int64(2)}
	svc := renderService(app, spec)
	svc.SetUID("service-uid")
	route := renderRoute(app, spec)
	route.SetUID("route-uid")
	route.SetGeneration(3)
	parent, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	route.Object["status"] = map[string]any{"parents": []any{map[string]any{
		"parentRef": parent[0], "controllerName": "example.com/gateway-controller", "conditions": readinessConditions(3, "Accepted", "ResolvedRefs"),
	}}}
	gateway := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "Gateway",
		"metadata": map[string]any{"name": "public", "namespace": "gateway-system", "uid": "gateway-uid", "generation": int64(4)},
		"spec":     map[string]any{"gatewayClassName": "class"},
		"status":   map[string]any{"conditions": readinessConditions(4, "Accepted", "Programmed")},
	}}
	class := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "GatewayClass",
		"metadata": map[string]any{"name": "class", "uid": "class-uid"},
		"spec":     map[string]any{"controllerName": "example.com/gateway-controller"},
	}}
	endpoint := func(id, addr string) map[string]any {
		return map[string]any{"addresses": []any{addr}, "conditions": map[string]any{"ready": true, "serving": true, "terminating": false},
			"targetRef": map[string]any{"kind": "Pod", "namespace": app.GetNamespace(), "uid": id}}
	}
	slice := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "discovery.k8s.io/v1", "kind": "EndpointSlice",
		"metadata": map[string]any{"name": "native-demo-xyz", "namespace": app.GetNamespace(), "uid": "endpoints-uid",
			"labels": map[string]any{"kubernetes.io/service-name": svc.GetName()}},
		"addressType": "IPv4", "ports": []any{map[string]any{"name": "http", "port": int64(8080), "protocol": "TCP"}},
		"endpoints": []any{endpoint("pod-a", "10.1.0.1"), endpoint("pod-b", "10.1.0.2")},
	}}
	slice.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "v1", Kind: "Service", Name: svc.GetName(), UID: svc.GetUID()}})
	return map[string]*unstructured.Unstructured{"app": app, "deployment": dep, "service": svc, "route": route, "gateway": gateway, "class": class, "slice": slice}, app
}

func TestVerifyRouteReadinessRejectsStaleOrWrongBackends(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]*unstructured.Unstructured)
		pass   bool
	}{
		{"ready", func(map[string]*unstructured.Unstructured) {}, true},
		{"stale Application", func(m map[string]*unstructured.Unstructured) { m["app"].SetGeneration(2) }, false},
		{"stale deployment", func(m map[string]*unstructured.Unstructured) { m["deployment"].SetGeneration(3) }, false},
		{"foreign service", func(m map[string]*unstructured.Unstructured) { m["service"].SetOwnerReferences(nil) }, false},
		{"stale route", func(m map[string]*unstructured.Unstructured) { m["route"].SetGeneration(4) }, false},
		{"wrong controller", func(m map[string]*unstructured.Unstructured) {
			m["class"].Object["spec"] = map[string]any{"controllerName": "another.example/controller"}
		}, false},
		{"stale Gateway", func(m map[string]*unstructured.Unstructured) { m["gateway"].SetGeneration(5) }, false},
		{"wrong route hostnames", func(m map[string]*unstructured.Unstructured) {
			_ = unstructured.SetNestedStringSlice(m["route"].Object, []string{"other.example.com"}, "spec", "hostnames")
		}, false},
		{"wrong route backend", func(m map[string]*unstructured.Unstructured) {
			_ = unstructured.SetNestedSlice(m["route"].Object, []any{map[string]any{"backendRefs": []any{map[string]any{"name": "foreign", "port": int64(8080)}}}}, "spec", "rules")
		}, false},
		{"missing endpoint", func(m map[string]*unstructured.Unstructured) {
			ep := m["slice"].Object["endpoints"].([]any)
			m["slice"].Object["endpoints"] = ep[:1]
		}, false},
		{"terminating endpoint", func(m map[string]*unstructured.Unstructured) {
			ep := m["slice"].Object["endpoints"].([]any)
			ep[0].(map[string]any)["conditions"] = map[string]any{"ready": true, "terminating": true}
		}, false},
		{"foreign endpoint owner", func(m map[string]*unstructured.Unstructured) { m["slice"].SetOwnerReferences(nil) }, false},
		{"wrong endpoint port", func(m map[string]*unstructured.Unstructured) {
			m["slice"].Object["ports"] = []any{map[string]any{"name": "http", "protocol": "TCP", "port": int64(80)}}
		}, false},
		{"duplicate endpoint", func(m map[string]*unstructured.Unstructured) {
			ep := m["slice"].Object["endpoints"].([]any)
			ep[0].(map[string]any)["targetRef"] = ep[1].(map[string]any)["targetRef"]
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, app := routingFixture(t)
			tc.change(m)
			client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
				ApplicationGVR: "ApplicationList", deploymentGVR: "DeploymentList", serviceGVR: "ServiceList", routeGVR: "HTTPRouteList", gatewayGVR: "GatewayList", gatewayClassGVR: "GatewayClassList", endpointGVR: "EndpointSliceList",
			})
			for key, gvr := range map[string]schema.GroupVersionResource{"app": ApplicationGVR, "deployment": deploymentGVR, "service": serviceGVR, "route": routeGVR, "gateway": gatewayGVR, "class": gatewayClassGVR, "slice": endpointGVR} {
				if err := client.Tracker().Create(gvr, m[key], m[key].GetNamespace()); err != nil {
					t.Fatal(err)
				}
			}
			result, err := VerifyRouteReadiness(context.Background(), client, app.GetNamespace(), app.GetName(), types.UID("app-uid"))
			if tc.pass {
				if err != nil || result.ReadyEndpoints != 2 || result.DesiredPods != 2 || result.Gateway != "gateway-system/public" {
					t.Fatalf("unexpected result %+v, %v", result, err)
				}
			} else if err == nil {
				t.Fatalf("unsafe routing state accepted: %+v", result)
			}
			for _, a := range client.Actions() {
				if a.GetVerb() != "get" && a.GetVerb() != "list" {
					t.Fatalf("verification wrote to the API: %s", a.GetVerb())
				}
			}
		})
	}
}

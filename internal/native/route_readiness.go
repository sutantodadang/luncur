package native

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

var (
	gatewayGVR      = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}
	gatewayClassGVR = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gatewayclasses"}
	endpointGVR     = schema.GroupVersionResource{Group: "discovery.k8s.io", Version: "v1", Resource: "endpointslices"}
)

// RouteReadiness is a snapshot of live Kubernetes control-plane and backend
// state, not a guarantee of external DNS, TLS, traffic or data correctness.
type RouteReadiness struct {
	Namespace      string    `json:"namespace"`
	Application    string    `json:"application"`
	ApplicationUID types.UID `json:"applicationUID"`
	Route          string    `json:"route"`
	Gateway        string    `json:"gateway"`
	Hostnames      []string  `json:"hostnames"`
	ReadyEndpoints int       `json:"readyEndpoints"`
	DesiredPods    int64     `json:"desiredPods"`
}

// VerifyRouteReadiness uses only live GETs and a bounded EndpointSlice list.
// It requires explicit identity, an observed current rollout, an owned
// unmodified simple Service/HTTPRoute, matching GatewayClass controller
// status and sufficient nonterminating endpoints. It never alters routing.
func VerifyRouteReadiness(ctx context.Context, client dynamic.Interface, ns, name string, uid types.UID) (RouteReadiness, error) {
	var out RouteReadiness
	if client == nil || len(validation.IsDNS1123Label(ns)) != 0 || len(validation.IsDNS1035Label(name)) != 0 || uid == "" {
		return out, fmt.Errorf("valid namespace, Application name and reviewed UID required")
	}
	get := func(gvr schema.GroupVersionResource, namespace, name string) (*unstructured.Unstructured, error) {
		var r dynamic.ResourceInterface = client.Resource(gvr)
		if namespace != "" {
			r = client.Resource(gvr).Namespace(namespace)
		}
		obj, err := r.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("read %s %s/%s: %w", gvr.Resource, namespace, name, err)
		}
		if obj.GetUID() == "" || obj.GetDeletionTimestamp() != nil {
			return nil, fmt.Errorf("%s %s/%s is not persisted or is terminating", gvr.Resource, namespace, name)
		}
		return obj, nil
	}
	app, err := get(ApplicationGVR, ns, name)
	if err != nil {
		return out, err
	}
	if app.GetUID() != uid || app.GetResourceVersion() == "" || app.GetGeneration() == 0 || stringField(app.Object, "status", "phase") != "Ready" ||
		integer(app.Object, "status", "observedGeneration") != app.GetGeneration() || !currentCondition(conditions(app.Object, "status", "conditions"), "Ready", app.GetGeneration()) {
		return out, fmt.Errorf("application identity or current Ready status not verified")
	}
	spec, err := decodeSpec(app, true)
	if err != nil {
		return out, err
	}
	if spec.Kind != "web" || spec.Route == nil {
		return out, fmt.Errorf("web Application with a declared route required")
	}
	if spec.ReleaseRef != nil {
		ref, release, err := ReadRelease(ctx, client, ns, spec.ReleaseRef.Name)
		if err != nil {
			return out, err
		}
		if ref != *spec.ReleaseRef {
			return out, fmt.Errorf("application release identity changed")
		}
		spec.Image = release.Image
	}
	child := childName(app)
	dep, err := get(deploymentGVR, ns, child)
	if err != nil {
		return out, err
	}
	st := deploymentState(dep, spec)
	containers, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "containers")
	if !ownedBy(dep, app) || dep.GetGeneration() == 0 || st.phase != "Ready" || st.desired <= 0 ||
		len(containers) != 1 || stringField(asMap(containers[0]), "image") != spec.Image ||
		stringField(app.Object, "status", "resolvedImage") != spec.Image {
		return out, fmt.Errorf("owned Deployment must have a current ready rollout of the declared image")
	}
	svc, err := get(serviceGVR, ns, child)
	if err != nil {
		return out, err
	}
	selector, _, _ := unstructured.NestedMap(svc.Object, "spec", "selector")
	ports, _, _ := unstructured.NestedSlice(svc.Object, "spec", "ports")
	port := map[string]any{}
	if len(ports) == 1 {
		port = asMap(ports[0])
	}
	if !ownedBy(svc, app) || stringField(svc.Object, "spec", "type") != "ClusterIP" ||
		!reflect.DeepEqual(selector, labels(app)) || len(ports) != 1 || port["name"] != "http" ||
		integer(port, "port") != int64(spec.servicePort()) || port["targetPort"] != "http" || port["protocol"] != "TCP" ||
		len(conditions(svc.Object, "spec", "externalIPs")) != 0 {
		return out, fmt.Errorf("owned Service no longer matches declared backend")
	}
	route, err := get(routeGVR, ns, child)
	if err != nil {
		return out, err
	}
	if !ownedBy(route, app) || route.GetGeneration() == 0 || !matchesSimpleRoute(route, spec.Route, child, spec.servicePort()) {
		return out, fmt.Errorf("owned HTTPRoute no longer matches declared Gateway, hostnames and backend")
	}
	gns := spec.Route.GatewayNamespace
	if gns == "" {
		gns = ns
	}
	gateway, err := get(gatewayGVR, gns, spec.Route.GatewayName)
	if err != nil {
		return out, err
	}
	class, err := get(gatewayClassGVR, "", stringField(gateway.Object, "spec", "gatewayClassName"))
	if err != nil {
		return out, err
	}
	controller := stringField(class.Object, "spec", "controllerName")
	if controller == "" || gateway.GetGeneration() == 0 || !currentCondition(conditions(gateway.Object, "status", "conditions"), "Accepted", gateway.GetGeneration()) ||
		!currentCondition(conditions(gateway.Object, "status", "conditions"), "Programmed", gateway.GetGeneration()) {
		return out, fmt.Errorf("gateway is not currently accepted and programmed")
	}
	accepted := false
	for _, item := range conditions(route.Object, "status", "parents") {
		p := asMap(item)
		if stringField(p, "controllerName") == controller && matchesParent(asMap(p["parentRef"]), ns, gns, spec.Route.GatewayName) &&
			currentCondition(conditions(p, "conditions"), "Accepted", route.GetGeneration()) &&
			currentCondition(conditions(p, "conditions"), "ResolvedRefs", route.GetGeneration()) {
			accepted = true
		}
	}
	if !accepted {
		return out, fmt.Errorf("HTTPRoute status lacks current Accepted and ResolvedRefs from the GatewayClass controller")
	}

	list, err := client.Resource(endpointGVR).Namespace(ns).List(ctx, metav1.ListOptions{
		LabelSelector: "kubernetes.io/service-name=" + child, Limit: 500,
	})
	if err != nil {
		return out, fmt.Errorf("read EndpointSlices: %w", err)
	}
	if list.GetContinue() != "" || len(list.Items) > 500 {
		return out, fmt.Errorf("EndpointSlice inventory exceeds readiness limit")
	}
	ready := map[string]bool{}
	for _, item := range list.Items {
		if item.GetDeletionTimestamp() != nil {
			continue
		}
		owner := metav1.GetControllerOf(&item)
		// EndpointSlice controller owner references need not set Controller;
		// accept precisely the owning core Service UID, not a label alone.
		if owner == nil {
			for _, ref := range item.GetOwnerReferences() {
				if ref.APIVersion == "v1" && ref.Kind == "Service" && ref.Name == child && ref.UID == svc.GetUID() {
					owner = &ref
					break
				}
			}
		}
		if owner == nil || owner.APIVersion != "v1" || owner.Kind != "Service" || owner.Name != child || owner.UID != svc.GetUID() {
			return out, fmt.Errorf("EndpointSlice with unexpected Service ownership")
		}
		validPort := false
		for _, p := range conditions(item.Object, "ports") {
			ep := asMap(p)
			if ep["name"] == "http" && integer(ep, "port") == int64(spec.Port) && ep["protocol"] == "TCP" {
				validPort = true
			}
		}
		if !validPort {
			continue
		}
		for _, e := range conditions(item.Object, "endpoints") {
			ep := asMap(e)
			c := asMap(ep["conditions"])
			target := asMap(ep["targetRef"])
			if c["ready"] == true && c["terminating"] != true && c["serving"] != false &&
				target["kind"] == "Pod" && target["namespace"] == ns && len(conditions(ep, "addresses")) > 0 {
				if id := stringField(target, "uid"); id != "" {
					ready[id] = true
				}
			}
		}
	}
	if int64(len(ready)) < st.desired {
		return out, fmt.Errorf("only %d distinct ready backend Pods in EndpointSlices, expected at least %d", len(ready), st.desired)
	}
	// Detect edits to the Application while inspecting the other resources.
	// This is still a cross-object snapshot, not a transactional guarantee.
	current, err := get(ApplicationGVR, ns, name)
	if err != nil {
		return out, err
	}
	if current.GetUID() != uid || current.GetResourceVersion() != app.GetResourceVersion() {
		return out, fmt.Errorf("Application changed during route verification; retry")
	}
	return RouteReadiness{Namespace: ns, Application: name, ApplicationUID: uid, Route: child,
		Gateway: gns + "/" + gateway.GetName(), Hostnames: slices.Clone(spec.Route.Hostnames), ReadyEndpoints: len(ready), DesiredPods: st.desired}, nil
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func currentCondition(list []any, kind string, generation int64) bool {
	for _, raw := range list {
		c := asMap(raw)
		if c["type"] == kind && c["status"] == "True" && integer(c, "observedGeneration") == generation {
			return true
		}
	}
	return false
}

func matchesParent(p map[string]any, ns, gatewayNS, name string) bool {
	pns := stringField(p, "namespace")
	if pns == "" {
		pns = ns
	}
	group, kind := stringField(p, "group"), stringField(p, "kind")
	return pns == gatewayNS && p["name"] == name && (p["group"] == nil || group == gatewayGVR.Group) &&
		(p["kind"] == nil || kind == "Gateway") && p["sectionName"] == nil && p["port"] == nil
}

func matchesSimpleRoute(route *unstructured.Unstructured, expected *Route, service string, servicePort int32) bool {
	gns := expected.GatewayNamespace
	if gns == "" {
		gns = route.GetNamespace()
	}
	parents := conditions(route.Object, "spec", "parentRefs")
	hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
	want := slices.Clone(expected.Hostnames)
	slices.Sort(hosts)
	slices.Sort(want)
	if len(parents) != 1 || !matchesParent(asMap(parents[0]), route.GetNamespace(), gns, expected.GatewayName) || !slices.Equal(hosts, want) {
		return false
	}
	rules := conditions(route.Object, "spec", "rules")
	if len(rules) != 1 {
		return false
	}
	rule := asMap(rules[0])
	for k := range rule {
		if k != "matches" && k != "backendRefs" {
			return false // filters, timeouts or other routing changes need explicit review
		}
	}
	matches := conditions(rule, "matches")
	if len(matches) > 1 || (len(matches) == 1 && !reflect.DeepEqual(asMap(matches[0]), map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/"}})) {
		return false
	}
	refs := conditions(rule, "backendRefs")
	if len(refs) != 1 {
		return false
	}
	ref := asMap(refs[0])
	for k := range ref {
		if k != "group" && k != "kind" && k != "name" && k != "namespace" && k != "port" && k != "weight" {
			return false
		}
	}
	group, kind, namespace := stringField(ref, "group"), stringField(ref, "kind"), stringField(ref, "namespace")
	return group == "" && (kind == "" || kind == "Service") && (namespace == "" || namespace == route.GetNamespace()) &&
		ref["name"] == service && integer(ref, "port") == int64(servicePort) && (ref["weight"] == nil || integer(ref, "weight") == 1)
}

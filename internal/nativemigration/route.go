package nativemigration

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"

	"github.com/sutantodadang/luncur/internal/native"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

const annotationRoute = "luncur.dev/migration-route"

var gatewayGVR = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}

type RouteCutoverResult struct {
	Unchanged     bool         `json:"unchanged,omitempty"`
	Status        Status       `json:"status"`
	SourceIngress string       `json:"sourceIngress,omitempty"`
	Route         native.Route `json:"route"`
	Warnings      []string     `json:"warnings,omitempty"`
}

// CutoverRoute attaches a reviewed native Gateway route to an already active
// migration Application. It verifies the target is Ready, derives hostnames
// only from the supported legacy Ingress shape, and leaves legacy Ingress,
// DNS and TLS configuration unchanged for an explicit external traffic switch.
func (s Service) CutoverRoute(ctx context.Context, reviewed Plan, expectedUID, gatewayName, gatewayNamespace string, dryRun bool) (RouteCutoverResult, error) {
	var out RouteCutoverResult
	out.Warnings = []string{
		"Native route is attached only to a Ready target. Legacy Ingress, DNS and TLS remain unchanged; verify Gateway listeners/TLS, then switch public traffic deliberately.",
		"Use route rollback only after restoring the previous public routing path if needed.",
	}
	if reviewed.Version != 1 || reviewed.ID == "" || expectedUID == "" {
		return out, fmt.Errorf("reviewed plan and target UID required")
	}
	expectedID := reviewed.ID
	if err := reviewed.seal(); err != nil || reviewed.ID != expectedID || len(reviewed.Blockers) > 0 {
		return out, fmt.Errorf("invalid or blocked reviewed plan")
	}
	if reviewed.Desired.Cron != nil || reviewed.Desired.Kind != "web" || reviewed.Desired.Port == 0 {
		return out, fmt.Errorf("route cutover requires an active web Application")
	}
	if reviewed.Desired.Route != nil {
		return out, fmt.Errorf("reviewed plan unexpectedly contains a route")
	}
	req := reviewed.Request
	if err := req.validate(); err != nil {
		return out, err
	}
	if len(validation.IsDNS1123Subdomain(gatewayName)) != 0 {
		return out, fmt.Errorf("valid target Gateway name required")
	}
	if gatewayNamespace != "" && len(validation.IsDNS1123Label(gatewayNamespace)) != 0 {
		return out, fmt.Errorf("invalid target Gateway namespace")
	}
	gatewayNS := gatewayNamespace
	if gatewayNS == "" {
		gatewayNS = req.TargetNamespace
	}
	sourceNS, err := s.Kube.CoreV1().Namespaces().Get(ctx, req.SourceNamespace, metav1.GetOptions{})
	if err != nil {
		return out, fmt.Errorf("read source namespace: %w", err)
	}
	targetNS, err := s.Kube.CoreV1().Namespaces().Get(ctx, req.TargetNamespace, metav1.GetOptions{})
	if err != nil {
		return out, fmt.Errorf("read target namespace: %w", err)
	}
	if string(sourceNS.UID) != reviewed.SourceNamespaceUID || string(targetNS.UID) != reviewed.TargetNamespaceUID || sourceNS.DeletionTimestamp != nil || targetNS.DeletionTimestamp != nil {
		return out, fmt.Errorf("namespace identity changed; do not cut over route")
	}
	ing, err := s.Kube.NetworkingV1().Ingresses(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		return out, fmt.Errorf("read source Ingress: %w", err)
	}
	if ing.DeletionTimestamp != nil || ing.UID == "" || ing.Labels["app.kubernetes.io/managed-by"] != "luncur" || ing.Labels["app.kubernetes.io/name"] != req.Name {
		return out, fmt.Errorf("source Ingress must be a live legacy Luncur-managed Ingress")
	}
	hosts, err := legacyIngressHosts(ing, req.Name)
	if err != nil {
		return out, err
	}
	gw, err := s.Dynamic.Resource(gatewayGVR).Namespace(gatewayNS).Get(ctx, gatewayName, metav1.GetOptions{})
	if err != nil {
		return out, fmt.Errorf("read target Gateway: %w", err)
	}
	if gw.GetDeletionTimestamp() != nil || gw.GetUID() == "" {
		return out, fmt.Errorf("target Gateway must be live with persisted identity")
	}
	route := native.Route{GatewayName: gatewayName, GatewayNamespace: gatewayNamespace, Hostnames: hosts}
	out.SourceIngress = req.SourceNamespace + "/" + ing.Name + "@" + string(ing.UID)
	out.Route = route
	routeHash, err := routeDigest(route)
	if err != nil {
		return out, err
	}
	r := s.Dynamic.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace)
	app, err := r.Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		return out, err
	}
	st := status(app)
	if st.PlanID != reviewed.ID || st.UID != expectedUID || app.GetResourceVersion() == "" || app.GetLabels()["app.kubernetes.io/managed-by"] != migrationManager {
		return out, fmt.Errorf("target is not the reviewed activated Application")
	}
	if st.Staged {
		return out, fmt.Errorf("activate the reviewed workload before route cutover")
	}
	ann := app.GetAnnotations()
	if ann[annotationSource] != req.SourceNamespace+"/"+req.Name || ann["luncur.dev/migration-source-uid"] != reviewed.SourceUID || ann["luncur.dev/migration-target-namespace-uid"] != reviewed.TargetNamespaceUID {
		return out, fmt.Errorf("staging identity differs from reviewed plan")
	}
	currentSpec, found, err := unstructured.NestedMap(app.Object, "spec")
	if err != nil || !found {
		return out, fmt.Errorf("target Application spec missing")
	}
	var current native.Spec
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(currentSpec, &current); err != nil {
		return out, fmt.Errorf("decode target Application spec: %w", err)
	}
	baseDesired, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&reviewed.Desired)
	if err != nil {
		return out, err
	}
	if current.Route != nil {
		if reflect.DeepEqual(*current.Route, route) && ann[annotationRoute] == routeHash {
			out.Unchanged = true
			out.Status = st
			return out, nil
		}
		return out, fmt.Errorf("target Application already has a different route")
	}
	if !sameSpec(currentSpec, baseDesired) {
		return out, fmt.Errorf("target Application settings changed; refusing route cutover")
	}
	if err := applicationReady(app); err != nil {
		return out, err
	}
	desired := reviewed.Desired
	desired.Route = &route
	desiredMap, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&desired)
	if err != nil {
		return out, err
	}
	patch, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": expectedUID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": app.GetResourceVersion()},
		{"op": "replace", "path": "/spec", "value": desiredMap},
		{"op": "add", "path": "/metadata/annotations/luncur.dev~1migration-route", "value": routeHash},
	})
	if err != nil {
		return out, err
	}
	preview, err := r.Patch(ctx, req.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: migrationManager, DryRun: []string{metav1.DryRunAll}})
	if err != nil {
		return out, fmt.Errorf("route cutover admission dry-run: %w", err)
	}
	previewSpec, _, _ := unstructured.NestedMap(preview.Object, "spec")
	if !sameSpec(previewSpec, desiredMap) || preview.GetAnnotations()[annotationRoute] != routeHash {
		return out, fmt.Errorf("admission changed route cutover spec; refusing to apply")
	}
	if dryRun {
		out.Status = status(preview)
		return out, nil
	}
	updated, err := r.Patch(ctx, req.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: migrationManager})
	if err != nil {
		return out, fmt.Errorf("apply route cutover: %w", err)
	}
	updatedSpec, _, _ := unstructured.NestedMap(updated.Object, "spec")
	if !sameSpec(updatedSpec, desiredMap) || updated.GetAnnotations()[annotationRoute] != routeHash {
		return out, fmt.Errorf("admission changed activated route spec; inspect target immediately")
	}
	out.Status = status(updated)
	return out, nil
}

// RollbackRoute removes only a route recorded by CutoverRoute on an otherwise
// unchanged activated Application. It never modifies legacy resources.
func (s Service) RollbackRoute(ctx context.Context, reviewed Plan, expectedUID string, dryRun bool) (RouteCutoverResult, error) {
	var out RouteCutoverResult
	out.Warnings = []string{
		"Only the native Gateway route is removed. Legacy Ingress, DNS and TLS are not modified.",
	}
	if reviewed.Version != 1 || reviewed.ID == "" || expectedUID == "" {
		return out, fmt.Errorf("reviewed plan and target UID required")
	}
	expectedID := reviewed.ID
	if err := reviewed.seal(); err != nil || reviewed.ID != expectedID || len(reviewed.Blockers) > 0 {
		return out, fmt.Errorf("invalid or blocked reviewed plan")
	}
	req := reviewed.Request
	if err := req.validate(); err != nil {
		return out, err
	}
	r := s.Dynamic.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace)
	app, err := r.Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		return out, err
	}
	st := status(app)
	ann := app.GetAnnotations()
	if st.PlanID != reviewed.ID || st.UID != expectedUID || app.GetResourceVersion() == "" || app.GetLabels()["app.kubernetes.io/managed-by"] != migrationManager {
		return out, fmt.Errorf("target is not the reviewed Application")
	}
	if ann[annotationRoute] == "" {
		return out, fmt.Errorf("target route was not configured by migration")
	}
	currentSpec, found, err := unstructured.NestedMap(app.Object, "spec")
	if err != nil || !found {
		return out, fmt.Errorf("target Application spec missing")
	}
	var current native.Spec
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(currentSpec, &current); err != nil {
		return out, fmt.Errorf("decode target Application spec: %w", err)
	}
	if current.Route == nil {
		return out, fmt.Errorf("target Application has no route")
	}
	digestNow, err := routeDigest(*current.Route)
	if err != nil {
		return out, err
	}
	if ann[annotationRoute] != digestNow {
		return out, fmt.Errorf("target route changed after migration cutover; refusing removal")
	}
	expected := reviewed.Desired
	expected.Route = current.Route
	expectedMap, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&expected)
	if err != nil {
		return out, err
	}
	if !sameSpec(currentSpec, expectedMap) {
		return out, fmt.Errorf("target Application settings changed; refusing route rollback")
	}
	out.Route = *current.Route
	desired := reviewed.Desired
	desired.Route = nil
	desiredMap, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&desired)
	if err != nil {
		return out, err
	}
	patch, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": expectedUID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": app.GetResourceVersion()},
		{"op": "replace", "path": "/spec", "value": desiredMap},
		{"op": "remove", "path": "/metadata/annotations/luncur.dev~1migration-route"},
	})
	if err != nil {
		return out, err
	}
	preview, err := r.Patch(ctx, req.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: migrationManager, DryRun: []string{metav1.DryRunAll}})
	if err != nil {
		return out, fmt.Errorf("route rollback admission dry-run: %w", err)
	}
	previewSpec, _, _ := unstructured.NestedMap(preview.Object, "spec")
	if !sameSpec(previewSpec, desiredMap) || preview.GetAnnotations()[annotationRoute] != "" {
		return out, fmt.Errorf("admission changed route rollback spec; refusing to apply")
	}
	if dryRun {
		out.Status = status(preview)
		return out, nil
	}
	updated, err := r.Patch(ctx, req.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: migrationManager})
	if err != nil {
		return out, fmt.Errorf("rollback route: %w", err)
	}
	updatedSpec, _, _ := unstructured.NestedMap(updated.Object, "spec")
	if !sameSpec(updatedSpec, desiredMap) || updated.GetAnnotations()[annotationRoute] != "" {
		return out, fmt.Errorf("admission changed rolled back route spec; inspect target immediately")
	}
	out.Status = status(updated)
	return out, nil
}

func legacyIngressHosts(ing *networkingv1.Ingress, appName string) ([]string, error) {
	if ing.Spec.DefaultBackend != nil || len(ing.Spec.Rules) == 0 || len(ing.Spec.Rules) > 16 {
		return nil, fmt.Errorf("legacy Ingress shape is unsupported for route cutover")
	}
	seen := map[string]bool{}
	hosts := make([]string, 0, len(ing.Spec.Rules))
	for _, rule := range ing.Spec.Rules {
		if len(validation.IsDNS1123Subdomain(rule.Host)) != 0 || seen[rule.Host] || rule.HTTP == nil || len(rule.HTTP.Paths) != 1 {
			return nil, fmt.Errorf("legacy Ingress host or rule shape is unsupported")
		}
		p := rule.HTTP.Paths[0]
		if p.Path != "/" || p.PathType == nil || *p.PathType != networkingv1.PathTypePrefix || p.Backend.Service == nil || p.Backend.Resource != nil || p.Backend.Service.Name != appName || p.Backend.Service.Port.Number != 80 || p.Backend.Service.Port.Name != "" {
			return nil, fmt.Errorf("legacy Ingress backend must route / to the legacy application Service on port 80")
		}
		seen[rule.Host] = true
		hosts = append(hosts, rule.Host)
	}
	sort.Strings(hosts)
	return hosts, nil
}

func routeDigest(route native.Route) (string, error) {
	raw, err := json.Marshal(route)
	if err != nil {
		return "", err
	}
	return digest(raw), nil
}

func applicationReady(app *unstructured.Unstructured) error {
	phase, _, _ := unstructured.NestedString(app.Object, "status", "phase")
	observed, _, _ := unstructured.NestedInt64(app.Object, "status", "observedGeneration")
	desired, _, _ := unstructured.NestedInt64(app.Object, "status", "desiredReplicas")
	available, _, _ := unstructured.NestedInt64(app.Object, "status", "availableReplicas")
	if phase != "Ready" || observed != app.GetGeneration() || desired <= 0 || available < desired {
		return fmt.Errorf("target Application is not currently Ready; wait for rollout before route cutover")
	}
	return nil
}

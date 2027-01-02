package server

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/sutantodadang/luncur/internal/nativemigration"
	"github.com/sutantodadang/luncur/internal/store"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// retirementEligible is a necessary ownership/readiness filter. Callers must
// still verify the live source, Service alias, ready endpoints, routes or
// schedule before deleting anything.
func retirementEligible(st nativemigration.Status) bool {
	if st.Staged || st.Deactivated || st.Deleting || st.UID == "" || st.Generation <= 0 {
		return false
	}
	if st.ObservedGeneration < st.Generation {
		return false
	}
	if st.Manager != "luncur" {
		return false
	}
	if st.Source != st.Namespace+"/"+st.Name {
		return false
	}
	if st.Replicas <= 0 {
		return false
	}
	if st.Phase == "Ready" {
		return true
	}
	return st.Scheduled && st.Phase == "Suspended" && st.ScheduleSuspended && st.Replicas == 1
}

type aliasServiceBackup struct {
	exists   bool
	uid      string
	rv       string
	selector map[string]string
	ports    []corev1.ServicePort
	labels   map[string]string
}

func captureAliasService(ctx context.Context, s *server, namespace, name string) (aliasServiceBackup, error) {
	cs, _ := s.kube.Clients()
	if cs == nil {
		return aliasServiceBackup{}, nil
	}
	svc, err := cs.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return aliasServiceBackup{}, nil
	}
	if err != nil {
		return aliasServiceBackup{}, err
	}
	selector := make(map[string]string, len(svc.Spec.Selector))
	for k, v := range svc.Spec.Selector {
		selector[k] = v
	}
	labels := make(map[string]string, len(svc.Labels))
	for k, v := range svc.Labels {
		labels[k] = v
	}
	return aliasServiceBackup{
		exists: true, uid: string(svc.UID), rv: svc.ResourceVersion,
		selector: selector, ports: append([]corev1.ServicePort(nil), svc.Spec.Ports...), labels: labels,
	}, nil
}

// restoreAliasService restores a captured Service only when the live object
// is still the same UID and resourceVersion we captured. A concurrent edit is
// reported as intervention-required rather than overwritten.
func restoreAliasService(ctx context.Context, s *server, namespace, name string, backup aliasServiceBackup) error {
	cs, _ := s.kube.Clients()
	if cs == nil {
		return fmt.Errorf("kubernetes typed client unavailable")
	}
	if !backup.exists {
		svc, err := cs.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if svc.ResourceVersion != backup.rv && backup.rv != "" {
			return fmt.Errorf("service changed during rollback")
		}
		uid := svc.UID
		if err := cs.CoreV1().Services(namespace).Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &svc.ResourceVersion}}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		return nil
	}
	svc, err := cs.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if string(svc.UID) != backup.uid || backup.rv == "" {
		return fmt.Errorf("service identity changed during rollback")
	}
	// Current object must still be the alias Service written by migration.
	if sel := svc.Spec.Selector; len(sel) != 1 || sel["luncur.dev/application-uid"] == "" {
		return fmt.Errorf("service selector changed during rollback")
	}
	svc.Spec.Selector = backup.selector
	if len(backup.ports) > 0 {
		svc.Spec.Ports = backup.ports
	}
	updated, err := cs.CoreV1().Services(namespace).Update(ctx, svc, metav1.UpdateOptions{})
	if err != nil {
		return err
	}
	if deviation := updated.ResourceVersion; deviation == "" {
		return fmt.Errorf("service rollback could not be verified")
	}
	return nil
}

type retirementTarget struct {
	kind string
	name string
	uid  types.UID
	rv   string
}

func (s *server) verifiedHTTPRoute(ctx context.Context, namespace, name, serviceName string, servicePort int32, serviceUID types.UID) (bool, error) {
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return true, fmt.Errorf("dynamic kubernetes client unavailable")
	}
	routes := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	route, err := dyn.Resource(routes).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if route.GetUID() == "" || route.GetDeletionTimestamp() != nil || route.GetGeneration() <= 0 {
		return true, fmt.Errorf("HTTPRoute is not persisted or is terminating")
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if len(parents) == 0 {
		return true, fmt.Errorf("HTTPRoute has no expected Gateway parent")
	}
	statusParents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	parentProof := func(ref map[string]any) bool {
		pns, _ := ref["namespace"].(string)
		if pns == "" {
			pns = namespace
		}
		pname, _ := ref["name"].(string)
		if pname == "" {
			return false
		}
		for _, raw := range statusParents {
			p, _ := raw.(map[string]any)
			if p == nil {
				continue
			}
			pr, _ := p["parentRef"].(map[string]any)
			rns, _ := pr["namespace"].(string)
			if rns == "" {
				rns = namespace
			}
			if pr["name"] != pname || rns != pns {
				continue
			}
			accepted, resolved := false, false
			list, _, _ := unstructured.NestedSlice(p, "conditions")
			for _, cr := range list {
				c, _ := cr.(map[string]any)
				if c == nil || c["status"] != "True" {
					continue
				}
				gen, _, _ := unstructured.NestedInt64(c, "observedGeneration")
				if gen != route.GetGeneration() {
					continue
				}
				switch c["type"] {
				case "Accepted":
					accepted = true
				case "ResolvedRefs":
					resolved = true
				}
			}
			if accepted && resolved {
				return true
			}
		}
		return false
	}
	for _, raw := range parents {
		ref, _ := raw.(map[string]any)
		if !parentProof(ref) {
			return true, fmt.Errorf("HTTPRoute parent is not currently Accepted and ResolvedRefs")
		}
	}
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if len(rules) == 0 {
		return true, fmt.Errorf("HTTPRoute has no backend rule")
	}
	targetFound := false
	for _, raw := range rules {
		rule, _ := raw.(map[string]any)
		refs, _, _ := unstructured.NestedSlice(rule, "backendRefs")
		if len(refs) == 0 {
			return true, fmt.Errorf("HTTPRoute rule has no backend")
		}
		for _, br := range refs {
			ref, _ := br.(map[string]any)
			if ref == nil || ref["name"] != serviceName {
				return true, fmt.Errorf("HTTPRoute backend does not target the application Service")
			}
			if kind, _ := ref["kind"].(string); kind != "" && kind != "Service" {
				return true, fmt.Errorf("HTTPRoute backend is not a Service")
			}
			if ns, _ := ref["namespace"].(string); ns != "" && ns != namespace {
				return true, fmt.Errorf("HTTPRoute backend is outside the application namespace")
			}
			if servicePort > 0 {
				port, _, _ := unstructured.NestedInt64(ref, "port")
				if port != int64(servicePort) {
					return true, fmt.Errorf("HTTPRoute backend port does not match the application Service")
				}
			}
			targetFound = true
		}
	}
	if !targetFound {
		return true, fmt.Errorf("HTTPRoute does not target the application Service")
	}
	// EndpointSlice ownership and ready target proof must match the live Service UID.
	slicesGVR := schema.GroupVersionResource{Group: "discovery.k8s.io", Version: "v1", Resource: "endpointslices"}
	slices, err := dyn.Resource(slicesGVR).Namespace(namespace).List(ctx, metav1.ListOptions{LabelSelector: "kubernetes.io/service-name=" + serviceName, Limit: 500})
	if err != nil {
		return true, fmt.Errorf("list EndpointSlices: %w", err)
	}
	if slices.GetContinue() != "" || len(slices.Items) > 500 {
		return true, fmt.Errorf("EndpointSlice inventory exceeds readiness limit")
	}
	ready := 0
	for i := range slices.Items {
		slice := &slices.Items[i]
		if slice.GetDeletionTimestamp() != nil {
			continue
		}
		ownerOK := false
		for _, ref := range slice.GetOwnerReferences() {
			if ref.APIVersion == "v1" && ref.Kind == "Service" && ref.Name == serviceName && ref.UID == serviceUID {
				ownerOK = true
				break
			}
		}
		if !ownerOK {
			return true, fmt.Errorf("EndpointSlice has unexpected Service ownership")
		}
		eps, _, _ := unstructured.NestedSlice(slice.Object, "endpoints")
		for _, raw := range eps {
			ep, _ := raw.(map[string]any)
			cond, _ := ep["conditions"].(map[string]any)
			target, _ := ep["targetRef"].(map[string]any)
			addresses, _, _ := unstructured.NestedStringSlice(ep, "addresses")
			if cond["ready"] == true && cond["terminating"] != true && cond["serving"] != false &&
				target["kind"] == "Pod" && target["namespace"] == namespace && len(addresses) > 0 && target["uid"] != "" && target["uid"] != nil {
				ready++
			}
		}
	}
	if ready == 0 {
		return true, fmt.Errorf("HTTPRoute has no ready EndpointSlice target")
	}
	return true, nil
}

func (s *server) verifiedIngress(ctx context.Context, namespace, name, serviceName string, servicePort int32, servicePortName string) (bool, error) {
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return false, fmt.Errorf("dynamic kubernetes client unavailable")
	}
	ingresses := schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}
	obj, err := dyn.Resource(ingresses).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if obj.GetUID() == "" || obj.GetDeletionTimestamp() != nil || obj.GetGeneration() <= 0 {
		return true, fmt.Errorf("ingress is not persisted or is terminating")
	}
	validBackend := func(raw any) bool {
		backend, _ := raw.(map[string]any)
		svc, _ := backend["service"].(map[string]any)
		if svc == nil || svc["name"] != serviceName {
			return false
		}
		port, _ := svc["port"].(map[string]any)
		if port == nil {
			return false
		}
		if n, ok := port["number"]; ok {
			switch v := n.(type) {
			case int64:
				return servicePort <= 0 || v == int64(servicePort)
			case float64:
				return servicePort <= 0 || int64(v) == int64(servicePort)
			}
		}
		if pn, _ := port["name"].(string); pn != "" && servicePortName != "" {
			return pn == servicePortName
		}
		return false
	}
	backendsChecked := 0
	hasBackend := false
	if raw, found, _ := unstructured.NestedFieldNoCopy(obj.Object, "spec", "defaultBackend"); found && raw != nil {
		backendsChecked++
		if !validBackend(raw) {
			return true, fmt.Errorf("ingress default backend does not target the application Service")
		}
		hasBackend = true
	}
	rules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
	for _, raw := range rules {
		rule, _ := raw.(map[string]any)
		httpRule, _ := rule["http"].(map[string]any)
		paths, _ := httpRule["paths"].([]any)
		for _, p := range paths {
			path, _ := p.(map[string]any)
			rawBackend, ok := path["backend"]
			if !ok {
				return true, fmt.Errorf("ingress path has no backend")
			}
			backendsChecked++
			if !validBackend(rawBackend) {
				return true, fmt.Errorf("ingress backend does not target the application Service and port")
			}
			hasBackend = true
		}
	}
	if backendsChecked == 0 || !hasBackend {
		return true, fmt.Errorf("ingress has no verified backend")
	}
	return true, nil
}

func (s *server) readyTargetPodUIDs(ctx context.Context, cs kubernetes.Interface, namespace, targetUID string) (map[types.UID]bool, error) {
	pods, err := cs.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "luncur.dev/application-uid=" + targetUID})
	if err != nil {
		return nil, err
	}
	ready := map[types.UID]bool{}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || pod.UID == "" {
			continue
		}
		for _, c := range pod.Status.Conditions {
			if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
				ready[pod.UID] = true
				break
			}
		}
	}
	return ready, nil
}

func (s *server) verifyAliasEndpoints(ctx context.Context, cs kubernetes.Interface, namespace, serviceName, targetUID string) error {
	readyUIDs, err := s.readyTargetPodUIDs(ctx, cs, namespace, targetUID)
	if err != nil {
		return err
	}
	if len(readyUIDs) == 0 {
		return fmt.Errorf("alias Service has no ready target pod")
	}
	eps, err := cs.CoreV1().Endpoints(namespace).Get(ctx, serviceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("alias Service endpoints missing: %w", err)
	}
	for _, subset := range eps.Subsets {
		for _, addr := range subset.Addresses {
			if addr.IP == "" || addr.TargetRef == nil || addr.TargetRef.Kind != "Pod" ||
				addr.TargetRef.Namespace != namespace || addr.TargetRef.UID == "" {
				continue
			}
			if readyUIDs[addr.TargetRef.UID] {
				return nil
			}
		}
	}
	return fmt.Errorf("alias Service endpoints do not target a ready native pod")
}

func (s *server) hasVerifiedRoute(ctx context.Context, namespace, name, serviceName string, servicePort int32, servicePortName string, serviceUID types.UID) error {
	hasIngress, err := s.verifiedIngress(ctx, namespace, name, serviceName, servicePort, servicePortName)
	if err != nil {
		return err
	}
	hasRoute, err := s.verifiedHTTPRoute(ctx, namespace, name, serviceName, servicePort, serviceUID)
	if err != nil {
		return err
	}
	if !hasIngress && !hasRoute {
		return fmt.Errorf("public route is not verified")
	}
	return nil
}

func (s *server) nativePodsReady(ctx context.Context, namespace, uid string) bool {
	if uid == "" || s.kube == nil {
		return false
	}
	pods, err := s.kube.PodInfos(ctx, namespace, "luncur.dev/application-uid="+uid)
	if err != nil {
		return false
	}
	for _, pod := range pods {
		if pod.Ready {
			return true
		}
	}
	return false
}

func (s *server) verifyRetirement(ctx context.Context, env store.Environment, a store.App, st nativemigration.Status) ([]retirementTarget, error) {
	if !retirementEligible(st) {
		return nil, fmt.Errorf("status is not retirement eligible")
	}
	if st.Namespace != env.Namespace || st.Name != a.Name {
		return nil, fmt.Errorf("native target is not the same owned namespace")
	}
	obj, err := s.nativeApplication(ctx, env.Namespace, a.Name)
	if err != nil {
		return nil, err
	}
	if string(obj.GetUID()) != st.UID || obj.GetDeletionTimestamp() != nil {
		return nil, fmt.Errorf("native target identity or lifecycle changed")
	}
	if obj.GetLabels()["app.kubernetes.io/managed-by"] != "luncur" || obj.GetAnnotations()[nativeSourceAnnotation] != env.Namespace+"/"+a.Name {
		return nil, fmt.Errorf("native target ownership changed")
	}
	if obj.GetGeneration() != st.Generation {
		return nil, fmt.Errorf("native target generation changed")
	}
	cs, dyn := s.kube.Clients()
	if cs == nil {
		return nil, fmt.Errorf("kubernetes typed client unavailable")
	}
	var proof []retirementTarget
	hasDeployment := false
	if dep, err := cs.AppsV1().Deployments(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
		hasDeployment = true
		if dep.Labels["app.kubernetes.io/managed-by"] == "luncur" || dep.Labels["app.kubernetes.io/managed-by"] == "luncur-native-migration" {
			proof = append(proof, retirementTarget{kind: "Deployment", name: dep.Name, uid: dep.UID, rv: dep.ResourceVersion})
		} else {
			return nil, fmt.Errorf("legacy Deployment ownership is not verified")
		}
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	hasCron := false
	if cj, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
		hasCron = true
		if cj.Labels["app.kubernetes.io/managed-by"] != "luncur" {
			return nil, fmt.Errorf("legacy CronJob ownership is not verified")
		}
		proof = append(proof, retirementTarget{kind: "CronJob", name: cj.Name, uid: cj.UID, rv: cj.ResourceVersion})
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	kind := a.Kind
	if kind == "" {
		kind = "web"
	}
	switch kind {
	case "cron":
		if !hasCron {
			return nil, fmt.Errorf("legacy CronJob missing")
		}
		nativeCron, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, "native-"+a.Name, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("native schedule not found: %w", err)
		}
		legacy, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		if legacy.Spec.Suspend == nil || !*legacy.Spec.Suspend || nativeCron.Spec.Schedule != legacy.Spec.Schedule {
			return nil, fmt.Errorf("cron schedule transition is not verified")
		}
	case "worker":
		if !hasDeployment {
			return nil, fmt.Errorf("legacy Deployment missing")
		}
		if !s.nativePodsReady(ctx, env.Namespace, st.UID) {
			return nil, fmt.Errorf("native worker has no ready pod")
		}
	default:
		if !hasDeployment {
			return nil, fmt.Errorf("legacy Deployment missing")
		}
		svc, err := cs.CoreV1().Services(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("alias Service missing: %w", err)
		}
		if svc.Spec.Selector["luncur.dev/application-uid"] != st.UID {
			return nil, fmt.Errorf("alias Service selector still points elsewhere")
		}
		port := int32(0)
		portName := ""
		if len(svc.Spec.Ports) > 0 {
			port = svc.Spec.Ports[0].Port
			portName = svc.Spec.Ports[0].Name
		}
		if err := s.verifyAliasEndpoints(ctx, cs, env.Namespace, a.Name, st.UID); err != nil {
			return nil, err
		}
		if !a.Internal {
			if err := s.hasVerifiedRoute(ctx, env.Namespace, a.Name, a.Name, port, portName, svc.UID); err != nil {
				return nil, fmt.Errorf("public route is not verified: %w", err)
			}
		}
	}
	// Capture optional children and source tracks once, before cutover effects.
	if dep, err := cs.AppsV1().Deployments(env.Namespace).Get(ctx, canaryName(a.Name), metav1.GetOptions{}); err == nil {
		if dep.Labels["app.kubernetes.io/managed-by"] != "luncur" ||
			dep.Labels["app.kubernetes.io/name"] != canaryName(a.Name) ||
			dep.Labels[canaryTrackLabel] != "canary" {
			return nil, fmt.Errorf("canary Deployment ownership is not verified")
		}
		if s.st != nil {
			siblings, listErr := s.st.ListAppsInEnv(env.ID)
			if listErr != nil {
				return nil, fmt.Errorf("cannot verify canary sibling ownership: %w", listErr)
			}
			for _, other := range siblings {
				if other.ID != a.ID && other.Name == canaryName(a.Name) {
					return nil, fmt.Errorf("canary name belongs to a separately registered application")
				}
			}
		}
		proof = append(proof, retirementTarget{kind: "Deployment", name: dep.Name, uid: dep.UID, rv: dep.ResourceVersion})
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	if hpa, err := cs.AutoscalingV2().HorizontalPodAutoscalers(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
		if hpa.Labels["app.kubernetes.io/managed-by"] != "luncur" {
			return nil, fmt.Errorf("legacy HorizontalPodAutoscaler ownership is not verified")
		}
		proof = append(proof, retirementTarget{kind: "HorizontalPodAutoscaler", name: hpa.Name, uid: hpa.UID, rv: hpa.ResourceVersion})
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	if pdb, err := cs.PolicyV1().PodDisruptionBudgets(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
		if pdb.Labels["app.kubernetes.io/managed-by"] != "luncur" {
			return nil, fmt.Errorf("legacy PodDisruptionBudget ownership is not verified")
		}
		proof = append(proof, retirementTarget{kind: "PodDisruptionBudget", name: pdb.Name, uid: pdb.UID, rv: pdb.ResourceVersion})
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	if dyn != nil {
		for _, item := range []struct {
			kind, name string
			gvr        schema.GroupVersionResource
		}{
			{"IngressRoute", splitName(a.Name) + "-web", schema.GroupVersionResource{Group: "traefik.io", Version: "v1alpha1", Resource: "ingressroutes"}},
			{"IngressRoute", splitName(a.Name) + "-websecure", schema.GroupVersionResource{Group: "traefik.io", Version: "v1alpha1", Resource: "ingressroutes"}},
			{"TraefikService", splitName(a.Name), schema.GroupVersionResource{Group: "traefik.io", Version: "v1alpha1", Resource: "traefikservices"}},
		} {
			obj, err := dyn.Resource(item.gvr).Namespace(env.Namespace).Get(ctx, item.name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if obj.GetLabels()["app.kubernetes.io/managed-by"] != "luncur" || obj.GetLabels()["app.kubernetes.io/name"] != a.Name {
				return nil, fmt.Errorf("%s ownership is not verified", item.kind)
			}
			proof = append(proof, retirementTarget{kind: item.kind, name: item.name, uid: obj.GetUID(), rv: obj.GetResourceVersion()})
		}
	}
	return proof, nil
}

func (s *server) retirementCurrentIdentity(ctx context.Context, cs kubernetes.Interface, namespace string, target retirementTarget) (types.UID, string, error) {
	switch target.kind {
	case "Deployment":
		o, err := cs.AppsV1().Deployments(namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return o.UID, o.ResourceVersion, nil
	case "CronJob":
		o, err := cs.BatchV1().CronJobs(namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return o.UID, o.ResourceVersion, nil
	case "HorizontalPodAutoscaler":
		o, err := cs.AutoscalingV2().HorizontalPodAutoscalers(namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return o.UID, o.ResourceVersion, nil
	case "PodDisruptionBudget":
		o, err := cs.PolicyV1().PodDisruptionBudgets(namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return o.UID, o.ResourceVersion, nil
	case "IngressRoute", "TraefikService":
		_, dyn := s.kube.Clients()
		if dyn == nil {
			return "", "", fmt.Errorf("dynamic client unavailable")
		}
		gvr := schema.GroupVersionResource{Group: "traefik.io", Version: "v1alpha1", Resource: "ingressroutes"}
		if target.kind == "TraefikService" {
			gvr.Resource = "traefikservices"
		}
		o, err := dyn.Resource(gvr).Namespace(namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return o.GetUID(), o.GetResourceVersion(), nil
	default:
		return "", "", fmt.Errorf("unsupported target kind %s", target.kind)
	}
}

// retireLegacyWorkload removes the old Deployment/CronJob/HPA/PDB only after
// the native cutover is verified. Failure leaves the source intact for the
// next sweep and reports pending cleanup.
func (s *server) retireLegacyWorkload(ctx context.Context, env store.Environment, a store.App) error {
	if s.kube == nil {
		return nil
	}
	targets, err := s.runtimeTargets(ctx)
	if err != nil {
		log.Printf("native retire %s/%s: pending cleanup: target lookup unavailable: %v", env.Namespace, a.Name, err)
		return fmt.Errorf("pending cleanup: target lookup unavailable: %w", err)
	}
	st, ok := targets[env.Namespace+"/"+a.Name]
	if !ok {
		return nil
	}
	proof, err := s.verifyRetirement(ctx, env, a, st)
	if err != nil {
		log.Printf("native retire %s/%s: pending cleanup: %v", env.Namespace, a.Name, err)
		return fmt.Errorf("pending cleanup: %w", err)
	}
	cs, _ := s.kube.Clients()
	if cs == nil {
		return fmt.Errorf("pending cleanup: kubernetes typed client unavailable")
	}
	var errs []string
	for _, target := range proof {
		if target.uid == "" || target.rv == "" {
			errs = append(errs, fmt.Sprintf("%s/%s missing captured identity", target.kind, target.name))
			continue
		}
		// Re-read before each delete and stop on any ownership or version
		// drift. The delete precondition remains bound to the identity captured
		// before cutover, never to the replacement just observed.
		curUID, curRV, getErr := s.retirementCurrentIdentity(ctx, cs, env.Namespace, target)
		if apierrors.IsNotFound(getErr) {
			continue
		}
		if getErr != nil {
			errs = append(errs, fmt.Sprintf("%s/%s: %v", target.kind, target.name, getErr))
			continue
		}
		if curUID != target.uid || curRV != target.rv {
			errs = append(errs, fmt.Sprintf("%s/%s identity or version changed", target.kind, target.name))
			continue
		}
		opts := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &target.uid, ResourceVersion: &target.rv}}
		var delErr error
		switch target.kind {
		case "Deployment":
			delErr = cs.AppsV1().Deployments(env.Namespace).Delete(ctx, target.name, opts)
		case "CronJob":
			delErr = cs.BatchV1().CronJobs(env.Namespace).Delete(ctx, target.name, opts)
		case "HorizontalPodAutoscaler":
			delErr = cs.AutoscalingV2().HorizontalPodAutoscalers(env.Namespace).Delete(ctx, target.name, opts)
		case "PodDisruptionBudget":
			delErr = cs.PolicyV1().PodDisruptionBudgets(env.Namespace).Delete(ctx, target.name, opts)
		case "IngressRoute", "TraefikService":
			delErr = s.kube.DeleteObjectIfUnchanged(ctx, env.Namespace, target.kind, target.name, target.uid, target.rv)
		default:
			delErr = fmt.Errorf("unsupported target kind %s", target.kind)
		}
		if delErr != nil && !apierrors.IsNotFound(delErr) {
			errs = append(errs, fmt.Sprintf("%s/%s: %v", target.kind, target.name, delErr))
		}
	}
	if len(errs) > 0 {
		msg := strings.Join(errs, "; ")
		log.Printf("native retire %s/%s: pending cleanup: %s", env.Namespace, a.Name, msg)
		return fmt.Errorf("pending cleanup: %s", msg)
	}
	return nil
}

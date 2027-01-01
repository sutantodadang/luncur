package kube

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	fakekube "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"
)

func TestGatewayMigrationInventoryListsIngressesAndNodeLB(t *testing.T) {
	ctx := context.Background()
	cs := fakekube.NewSimpleClientset(
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "vps"}},
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "traefik", Namespace: "kube-system"},
			Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, ExternalIPs: []string{"46.250.231.108"}},
		},
		&netv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "luncur-web"}},
	)
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	c := NewForTest(dyn, cs)

	ingresses, err := c.GatewayMigrationIngresses(ctx)
	if err != nil || len(ingresses) != 1 || ingresses[0].Namespace != "luncur-web" {
		t.Fatalf("Ingress inventory = %+v, err=%v", ingresses, err)
	}
	nodes, err := c.GatewayMigrationNodeCount(ctx)
	if err != nil || nodes != 1 {
		t.Fatalf("node count = %d, err=%v", nodes, err)
	}
	serviceType, address, err := c.GatewayMigrationTraefikService(ctx)
	if err != nil || serviceType != "LoadBalancer" || address != "46.250.231.108" {
		t.Fatalf("Traefik Service = %q/%q, err=%v", serviceType, address, err)
	}
}

func TestGatewayMigrationNamespaceCleanupRequiresOwnerMarker(t *testing.T) {
	ctx := context.Background()
	cs := fakekube.NewSimpleClientset()
	c := NewForTest(dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()), cs)
	if exists, err := c.GatewayMigrationSeimbangNamespaceExists(ctx); err != nil || exists {
		t.Fatalf("namespace exists=%v err=%v", exists, err)
	}
	if err := c.GatewayMigrationCreateNamespace(ctx, "migration-1"); err != nil {
		t.Fatal(err)
	}
	if err := c.GatewayMigrationDeleteNamespace(ctx, "wrong-owner"); err == nil {
		t.Fatal("namespace cleanup accepted wrong owner")
	}
	if err := c.GatewayMigrationDeleteNamespace(ctx, "migration-1"); err != nil {
		t.Fatal(err)
	}
	if exists, err := c.GatewayMigrationSeimbangNamespaceExists(ctx); err != nil || exists {
		t.Fatalf("namespace remains exists=%v err=%v", exists, err)
	}
}

func TestGatewayMigrationResourceConflictsChecksNamesWithoutSecrets(t *testing.T) {
	ctx := context.Background()
	route := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
		"metadata": map[string]any{"name": "web", "namespace": "luncur-web"},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		gvrByKind["Gateway"]: "GatewayList", gvrByKind["HTTPRoute"]: "HTTPRouteList",
		gvrByKind["Role"]: "RoleList", gvrByKind["RoleBinding"]: "RoleBindingList",
	}, route)
	c := NewForTest(dyn, fakekube.NewSimpleClientset())
	var conflicts []ResourceIdentity
	err := c.GatewayMigrationResourceConflicts(ctx, []netv1.Ingress{{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "luncur-web"}}}, func(kind, namespace, name string) {
		conflicts = append(conflicts, ResourceIdentity{Kind: kind, Namespace: namespace, Name: name})
	})
	if err != nil || len(conflicts) != 1 || conflicts[0].Kind != "HTTPRoute" {
		t.Fatalf("conflicts=%+v err=%v", conflicts, err)
	}
}

func TestGatewayMigrationListsTraefikResourceNamesOnly(t *testing.T) {
	ctx := context.Background()
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "traefik.io/v1alpha1", "kind": "Middleware",
		"metadata": map[string]any{"name": "auth", "namespace": "luncur-web"},
		"spec":     map[string]any{"basicAuth": map[string]any{"secret": "must-not-be-read"}},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		gvrByKind["IngressRoute"]:   "IngressRouteList",
		gvrByKind["Middleware"]:     "MiddlewareList",
		gvrByKind["TraefikService"]: "TraefikServiceList",
	})
	if _, err := dyn.Resource(gvrByKind["Middleware"]).Namespace("luncur-web").Create(ctx, obj, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	c := NewForTest(dyn, fakekube.NewSimpleClientset())
	var resources []ResourceIdentity
	err := c.GatewayMigrationTraefikResources(ctx, func(kind, namespace, name string) {
		resources = append(resources, ResourceIdentity{Kind: kind, Namespace: namespace, Name: name})
	})
	if err != nil || len(resources) != 1 {
		t.Fatalf("Traefik resources = %+v, err=%v", resources, err)
	}
	if resources[0] != (ResourceIdentity{Kind: "Middleware", Namespace: "luncur-web", Name: "auth"}) {
		t.Fatalf("resource identity = %+v", resources[0])
	}
}

func TestGatewayMigrationDeploymentReadsObjectWithoutSecretValues(t *testing.T) {
	ctx := context.Background()
	deployment := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "luncur", "namespace": "luncur-system"},
		"spec": map[string]any{"template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": "luncur", "image": "ghcr.io/example/luncur:v0.9.0", "args": []any{"serve", "--gateway-provider", "traefik"}}},
		}}},
	}}
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), deployment)
	c := NewForTest(dyn, fakekube.NewSimpleClientset())
	got, err := c.GatewayMigrationDeployment(ctx)
	if err != nil || got.GetName() != "luncur" {
		t.Fatalf("deployment = %v, err=%v", got, err)
	}
	image, args, err := c.GatewayMigrationDeploymentInfo(ctx)
	if err != nil || image != "ghcr.io/example/luncur:v0.9.0" || len(args) != 3 || args[2] != "traefik" {
		t.Fatalf("deployment info = %q/%v, err=%v", image, args, err)
	}
}

func TestGatewayMigrationSetsTraefikClusterIPAndRestoresAbsentConfig(t *testing.T) {
	ctx := context.Background()
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	c := NewForTest(dyn, fakekube.NewSimpleClientset())
	if err := c.GatewayMigrationSetTraefikServiceType(ctx, "ClusterIP"); err != nil {
		t.Fatal(err)
	}
	config, err := dyn.Resource(gvrByKind["HelmChartConfig"]).Namespace("kube-system").Get(ctx, "traefik", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	values, _, _ := unstructured.NestedString(config.Object, "spec", "valuesContent")
	var decoded map[string]any
	if err := yaml.Unmarshal([]byte(values), &decoded); err != nil {
		t.Fatal(err)
	}
	service := decoded["service"].(map[string]any)
	if service["type"] != "ClusterIP" {
		t.Fatalf("Traefik values = %v", decoded)
	}
	if err := c.GatewayMigrationRestoreTraefikHelmChartConfig(ctx, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(gvrByKind["HelmChartConfig"]).Namespace("kube-system").Get(ctx, "traefik", metav1.GetOptions{}); err == nil {
		t.Fatal("migration HelmChartConfig remains after restoring absent state")
	}
}

func TestGatewayMigrationMergesAndRestoresTraefikHelmChartConfig(t *testing.T) {
	ctx := context.Background()
	config := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "helm.cattle.io/v1", "kind": "HelmChartConfig",
		"metadata": map[string]any{"name": "traefik", "namespace": "kube-system"},
		"spec":     map[string]any{"valuesContent": "ports:\n  web:\n    expose:\n      default: true\n"},
	}}
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), config)
	c := NewForTest(dyn, fakekube.NewSimpleClientset())
	saved, existed, err := c.GatewayMigrationTraefikHelmChartConfig(ctx)
	if err != nil || !existed {
		t.Fatalf("read original config: existed=%v err=%v", existed, err)
	}
	if err := c.GatewayMigrationSetTraefikServiceType(ctx, "ClusterIP"); err != nil {
		t.Fatal(err)
	}
	updated, _, err := c.GatewayMigrationTraefikHelmChartConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(updated, &object); err != nil {
		t.Fatal(err)
	}
	valuesContent := object["spec"].(map[string]any)["valuesContent"].(string)
	var values map[string]any
	if err := yaml.Unmarshal([]byte(valuesContent), &values); err != nil {
		t.Fatal(err)
	}
	if values["ports"] == nil || values["service"].(map[string]any)["type"] != "ClusterIP" {
		t.Fatalf("existing Traefik values were not preserved: %v", values)
	}
	if err := c.GatewayMigrationRestoreTraefikHelmChartConfig(ctx, saved, true); err != nil {
		t.Fatal(err)
	}
	restored, _, err := c.GatewayMigrationTraefikHelmChartConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(saved) {
		t.Fatalf("restored HelmChartConfig differs: got %s want %s", restored, saved)
	}
}

func TestGatewayMigrationChangesOnlyLuncurProviderArg(t *testing.T) {
	ctx := context.Background()
	deployment := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "luncur", "namespace": "luncur-system"},
		"spec": map[string]any{"template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": "luncur", "image": "luncur:v0.10.0", "args": []any{"serve", "--cert-provider", "builtin", "--gateway-provider", "traefik"}}},
		}}},
	}}
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), deployment)
	c := NewForTest(dyn, fakekube.NewSimpleClientset())
	if err := c.GatewayMigrationSetLuncurProvider(ctx, "seimbang"); err != nil {
		t.Fatal(err)
	}
	provider, exists, err := c.DeploymentGatewayProvider(ctx)
	if err != nil || !exists || provider != "seimbang" {
		t.Fatalf("provider = %q exists=%v err=%v", provider, exists, err)
	}
	image, args, err := c.GatewayMigrationDeploymentInfo(ctx)
	if err != nil || image != "luncur:v0.10.0" || len(args) != 5 || args[4] != "seimbang" {
		t.Fatalf("image/args = %q/%v err=%v", image, args, err)
	}
}

func TestGatewayMigrationServiceLBReadyTracksHostPortOwners(t *testing.T) {
	ctx := context.Background()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "svclb-traefik", Namespace: "kube-system",
			Labels: map[string]string{"svccontroller.k3s.cattle.io/svcname": "traefik"},
		},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
	c := NewForTest(dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()), fakekube.NewSimpleClientset(pod))
	ready, err := c.GatewayMigrationServiceLBReady(ctx, "kube-system", "traefik", true)
	if err != nil || !ready {
		t.Fatalf("ServiceLB active ready=%v err=%v", ready, err)
	}
	ready, err = c.GatewayMigrationServiceLBReady(ctx, "kube-system", "traefik", false)
	if err != nil || ready {
		t.Fatalf("ServiceLB inactive ready=%v err=%v", ready, err)
	}
}

func TestGatewayMigrationWaitsForGatewayClassAndListeners(t *testing.T) {
	ctx := context.Background()
	class := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "GatewayClass",
		"metadata": map[string]any{"name": "seimbang"},
		"status":   map[string]any{"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}}},
	}}
	listenerStatus := map[string]any{"conditions": []any{
		map[string]any{"type": "Accepted", "status": "True"},
		map[string]any{"type": "Programmed", "status": "True"},
	}}
	gateway := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "Gateway",
		"metadata": map[string]any{"name": "web", "namespace": "luncur-web"},
		"status":   map[string]any{"listeners": []any{listenerStatus}},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		gvrByKind["GatewayClass"]: "GatewayClassList",
		gvrByKind["Gateway"]:      "GatewayList",
	})
	if _, err := dyn.Resource(gvrByKind["GatewayClass"]).Create(ctx, class, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(gvrByKind["Gateway"]).Namespace("luncur-web").Create(ctx, gateway, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	c := NewForTest(dyn, fakekube.NewSimpleClientset())
	if err := c.GatewayMigrationWaitGatewayClass(ctx, "seimbang", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := c.GatewayMigrationWaitGateway(ctx, "luncur-web", "web", time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayMigrationWaitDeploymentRequiresCurrentRollout(t *testing.T) {
	ctx := context.Background()
	ready := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "ready", "namespace": "luncur-system", "generation": int64(2)},
		"spec":     map[string]any{"replicas": int64(1)},
		"status":   map[string]any{"observedGeneration": int64(2), "updatedReplicas": int64(1), "readyReplicas": int64(1), "availableReplicas": int64(1)},
	}}
	stale := ready.DeepCopy()
	stale.SetName("stale")
	stale.Object["status"] = map[string]any{"observedGeneration": int64(1), "updatedReplicas": int64(0), "readyReplicas": int64(1), "availableReplicas": int64(1)}
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), ready, stale)
	c := NewForTest(dyn, fakekube.NewSimpleClientset())
	if err := c.GatewayMigrationWaitDeployment(ctx, "luncur-system", "ready", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer cancel()
	err := c.GatewayMigrationWaitDeployment(waitCtx, "luncur-system", "stale", time.Millisecond)
	if err == nil {
		t.Fatal("stale ReplicaSet was accepted as rollout complete")
	}
	if !strings.Contains(err.Error(), "Deployment generation 1/2") || !strings.Contains(err.Error(), "replicas updated=0 ready=1 available=1 desired=1") {
		t.Fatalf("rollout timeout omitted observed readiness details: %v", err)
	}
}

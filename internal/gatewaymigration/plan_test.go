package gatewaymigration

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildPlanAcceptsManagedIngressWithTLS(t *testing.T) {
	pathType := netv1.PathTypePrefix
	in := netv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name: "web", Namespace: "luncur-web",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"},
		},
		Spec: netv1.IngressSpec{
			Rules: []netv1.IngressRule{{
				Host: "web.example.test",
				IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
					Path: "/", PathType: &pathType,
					Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "web", Port: netv1.ServiceBackendPort{Number: 8080}}},
				}}}},
			}},
			TLS: []netv1.IngressTLS{{Hosts: []string{"web.example.test"}, SecretName: "web-tls"}},
		},
	}

	plan := BuildPlan(testInventory(in))
	if len(plan.Blockers) != 0 {
		t.Fatalf("unexpected blockers: %+v", plan.Blockers)
	}
	if len(plan.Ingresses) != 1 || plan.RouteCount != 1 {
		t.Fatalf("plan ingress/route counts = %d/%d, want 1/1", len(plan.Ingresses), plan.RouteCount)
	}
	if len(plan.Hosts) != 1 || plan.Hosts[0] != "web.example.test" {
		t.Fatalf("hosts = %v", plan.Hosts)
	}
	if len(plan.TLSSecrets) != 1 || plan.TLSSecrets[0] != "luncur-web/web-tls" {
		t.Fatalf("TLS secrets = %v", plan.TLSSecrets)
	}
}

func TestBuildPlanBlocksUnmanagedIngress(t *testing.T) {
	in := minimalIngress("external", "custom")
	plan := BuildPlan(testInventory(in))
	if len(plan.Blockers) == 0 || !containsBlocker(plan, "not managed by Luncur") {
		t.Fatalf("expected unmanaged Ingress blocker, got %+v", plan.Blockers)
	}
}

func TestBuildPlanBlocksUnsupportedIngressAnnotations(t *testing.T) {
	in := minimalIngress("app", "luncur")
	in.Annotations = map[string]string{"traefik.ingress.kubernetes.io/router.middlewares": "ns-auth@kubernetescrd"}
	plan := BuildPlan(testInventory(in))
	if len(plan.Blockers) == 0 || !containsBlocker(plan, "unsupported annotation") {
		t.Fatalf("expected annotation blocker, got %+v", plan.Blockers)
	}
}

func TestBuildPlanAllowsNeutralKubectlAnnotation(t *testing.T) {
	in := minimalIngress("app", "luncur")
	in.Annotations = map[string]string{"kubectl.kubernetes.io/last-applied-configuration": "{...}"}
	if plan := BuildPlan(testInventory(in)); len(plan.Blockers) != 0 {
		t.Fatalf("neutral annotation blocked: %+v", plan.Blockers)
	}
}

func TestBuildPlanBlocksIngressShapesThatCannotBeConverted(t *testing.T) {
	tests := map[string]func(*netv1.Ingress){
		"different host rules": func(in *netv1.Ingress) {
			pathType := netv1.PathTypePrefix
			in.Spec.Rules = append(in.Spec.Rules, netv1.IngressRule{
				Host: "other.example.test",
				IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
					Path: "/different", PathType: &pathType,
					Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "app", Port: netv1.ServiceBackendPort{Number: 8080}}},
				}}}},
			})
		},
		"non-service backend": func(in *netv1.Ingress) {
			in.Spec.Rules[0].HTTP.Paths[0].Backend = netv1.IngressBackend{Resource: &corev1.TypedLocalObjectReference{APIGroup: stringPointer("example.test"), Kind: "Thing", Name: "app"}}
		},
		"default backend mixed with host": func(in *netv1.Ingress) {
			in.Spec.DefaultBackend = &netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "fallback", Port: netv1.ServiceBackendPort{Number: 8080}}}
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			in := minimalIngress("app", "luncur")
			mutate(&in)
			if plan := BuildPlan(testInventory(in)); !containsBlocker(plan, "cannot be represented by Gateway API") {
				t.Fatalf("expected conversion blocker, got %+v", plan.Blockers)
			}
		})
	}
}

func TestBuildPlanBlocksTraefikCustomResources(t *testing.T) {
	inv := testInventory(minimalIngress("app", "luncur"))
	inv.TraefikResources = []ResourceRef{{Kind: "Middleware", Namespace: "luncur-web", Name: "auth"}}
	plan := BuildPlan(inv)
	if len(plan.Blockers) == 0 || !containsBlocker(plan, "Middleware luncur-web/auth") {
		t.Fatalf("expected custom resource blocker, got %+v", plan.Blockers)
	}
}

func TestBuildPlanBlocksExistingSeimbangNamespaceAndNameCollisions(t *testing.T) {
	inv := testInventory(minimalIngress("app", "luncur"))
	inv.SeimbangNamespaceExists = true
	inv.ResourceConflicts = []ResourceRef{{Kind: "HTTPRoute", Namespace: "luncur-web", Name: "app"}}
	plan := BuildPlan(inv)
	if !containsBlocker(plan, "seimbang-system namespace already exists") || !containsBlocker(plan, "HTTPRoute luncur-web/app") {
		t.Fatalf("existing resource conflicts were not blocked: %v", plan.Blockers)
	}
}

func TestBuildPlanBlocksUnsafeClusterAndProviderState(t *testing.T) {
	for name, mutate := range map[string]func(*Inventory){
		"wrong provider":        func(i *Inventory) { i.GatewayProvider = "seimbang" },
		"traefik cert provider": func(i *Inventory) { i.CertProvider = "traefik" },
		"old server image": func(i *Inventory) {
			i.LuncurImage = "ghcr.io/sutantodadang/luncur:v0.8.1"
			i.RequiredLuncurImage = "ghcr.io/sutantodadang/luncur:v0.10.0"
		},
		"values secrets":     func(i *Inventory) { i.TraefikConfigUsesValuesSecrets = true },
		"multiple nodes":     func(i *Inventory) { i.NodeCount = 2 },
		"no public address":  func(i *Inventory) { i.PublicAddress = "" },
		"Gateway API absent": func(i *Inventory) { i.GatewayAPIReady = false },
	} {
		t.Run(name, func(t *testing.T) {
			inv := testInventory(minimalIngress("app", "luncur"))
			mutate(&inv)
			if plan := BuildPlan(inv); len(plan.Blockers) == 0 {
				t.Fatal("expected preflight blocker")
			}
		})
	}
}

func testInventory(ingress netv1.Ingress) Inventory {
	return Inventory{
		GatewayProvider: "traefik", CertProvider: "builtin", NodeCount: 1,
		PublicAddress: "46.250.231.108", GatewayAPIReady: true,
		TraefikServiceType: "LoadBalancer", Ingresses: []netv1.Ingress{ingress},
	}
}

func minimalIngress(name, manager string) netv1.Ingress {
	pathType := netv1.PathTypePrefix
	return netv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "luncur-web", Labels: map[string]string{"app.kubernetes.io/managed-by": manager}},
		Spec: netv1.IngressSpec{Rules: []netv1.IngressRule{{
			Host: "app.example.test",
			IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
				Path: "/", PathType: &pathType,
				Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "app", Port: netv1.ServiceBackendPort{Number: 8080}}},
			}}}},
		}}},
	}
}

func containsBlocker(plan Plan, part string) bool {
	for _, blocker := range plan.Blockers {
		if strings.Contains(blocker, part) {
			return true
		}
	}
	return false
}

func stringPointer(value string) *string { return &value }

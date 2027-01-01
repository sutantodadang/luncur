package nativetenant

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func example() Config {
	c := DefaultConfig()
	c.Namespace, c.Image = "team-a", "registry.example.com/luncur:dev"
	return c
}

func lookup[T runtime.Object](t *testing.T, objects []runtime.Object, ns, name string) T {
	t.Helper()
	for _, obj := range objects {
		if typed, ok := obj.(T); ok {
			metadata := obj.(metav1.Object)
			if metadata.GetNamespace() == ns && metadata.GetName() == name {
				return typed
			}
		}
	}
	var zero T
	t.Fatalf("missing %T %s/%s", zero, ns, name)
	return zero
}

func TestTenantRenderValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Config)
	}{
		{"negative GPU quota", func(c *Config) { c.GPUQuota = -1 }},
		{"empty tenant", func(c *Config) { c.Namespace = "" }},
		{"system tenant", func(c *Config) { c.Namespace = "kube-system" }},
		{"reserved Luncur namespace", func(c *Config) { c.Namespace = "luncur-native-system"; c.OperatorNamespace = "other-system" }},
		{"default tenant", func(c *Config) { c.Namespace = "default" }},
		{"tenant too long", func(c *Config) { c.Namespace = strings.Repeat("a", 41) }},
		{"same namespace", func(c *Config) { c.OperatorNamespace = c.Namespace }},
		{"reserved operator", func(c *Config) { c.OperatorNamespace = "kube-public" }},
		{"no image", func(c *Config) { c.Image = "" }},
		{"image injection", func(c *Config) { c.Image = "a\n---\nkind: Role" }},
		{"system viewer", func(c *Config) { c.ViewerGroup = "system:authenticated" }},
		{"system writer", func(c *Config) { c.WriterGroup = "system:masters" }},
		{"wildcard group", func(c *Config) { c.WriterGroup = "*" }},
		{"bad group", func(c *Config) { c.WriterGroup = "group\nname" }},
		{"empty DNS label", func(c *Config) { c.DNSLabelValue = "" }},
		{"bad DNS key", func(c *Config) { c.DNSLabelKey = "a/b/c" }},
		{"DNS tenant", func(c *Config) { c.DNSNamespace = c.Namespace }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := example()
			tc.edit(&c)
			if data, err := Render(c); err == nil || len(data) != 0 {
				t.Fatalf("unsafe config: data=%s, error=%v", data, err)
			}
		})
	}
}

func TestTenantRenderDeterministicAndScoped(t *testing.T) {
	c := example()
	a, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(c)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("non-deterministic render", err)
	}
	dec := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(a), 4096)
	count := 0
	for {
		var o map[string]any
		if err := dec.Decode(&o); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatal(err)
		}
		count++
		if o["apiVersion"] == "" || o["kind"] == "" || o["status"] != nil {
			t.Fatalf("invalid manifest: %v", o)
		}
		m := o["metadata"].(map[string]any)
		if m["name"] == "" || m["creationTimestamp"] != nil {
			t.Fatalf("bad metadata: %v", m)
		}
		if o["kind"] != "Namespace" && m["namespace"] != c.Namespace && m["namespace"] != c.OperatorNamespace {
			t.Fatalf("escaping scope: %v", o)
		}
		switch o["kind"] {
		case "ClusterRole", "ClusterRoleBinding", "CustomResourceDefinition", "Secret", "Ingress", "Service":
			t.Fatalf("unexpected resource: %v", o)
		}
	}
	objs, err := Objects(c)
	if err != nil || count != len(objs) {
		t.Fatalf("rendered %d, objects %d, error %v", count, len(objs), err)
	}
	for _, o := range objs {
		if rb, ok := o.(*rbacv1.RoleBinding); ok && rb.Subjects[0].Kind != "ServiceAccount" {
			t.Fatalf("unexpected group binding: %v", rb)
		}
	}
}

func TestTenantSecurityPolicy(t *testing.T) {
	c := example()
	c.DNSNamespace, c.DNSLabelKey, c.DNSLabelValue = "dns-system", "app", "dns"
	objs, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	ns := lookup[*corev1.Namespace](t, objs, "", c.Namespace)
	for _, level := range []string{"enforce", "warn", "audit"} {
		if ns.Labels["pod-security.kubernetes.io/"+level] != "restricted" {
			t.Fatal("restricted profile missing", level)
		}
	}
	deny := lookup[*networkingv1.NetworkPolicy](t, objs, c.Namespace, "luncur-deny-by-default")
	if len(deny.Spec.PodSelector.MatchLabels) != 0 || len(deny.Spec.PodSelector.MatchExpressions) != 0 ||
		!slices.Contains(deny.Spec.PolicyTypes, networkingv1.PolicyTypeIngress) || !slices.Contains(deny.Spec.PolicyTypes, networkingv1.PolicyTypeEgress) ||
		len(deny.Spec.Ingress) != 0 || len(deny.Spec.Egress) != 0 {
		t.Fatal("default deny does not isolate all pods")
	}
	within := lookup[*networkingv1.NetworkPolicy](t, objs, c.Namespace, "luncur-within-tenant")
	for _, p := range []networkingv1.NetworkPolicyPeer{within.Spec.Ingress[0].From[0], within.Spec.Egress[0].To[0]} {
		if p.NamespaceSelector != nil || p.PodSelector == nil || p.IPBlock != nil || len(p.PodSelector.MatchLabels) != 0 {
			t.Fatalf("peer is not namespace local: %+v", p)
		}
	}
	dns := lookup[*networkingv1.NetworkPolicy](t, objs, c.Namespace, "luncur-tenant-dns")
	r := dns.Spec.Egress[0]
	if len(r.To) != 1 || r.To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != c.DNSNamespace ||
		r.To[0].PodSelector.MatchLabels[c.DNSLabelKey] != c.DNSLabelValue || len(r.Ports) != 2 ||
		*r.Ports[0].Protocol != corev1.ProtocolUDP || *r.Ports[1].Protocol != corev1.ProtocolTCP {
		t.Fatal("DNS rule is not constrained to explicit peers and ports")
	}
	for _, p := range r.Ports {
		if p.Port.IntVal != 53 || p.EndPort != nil {
			t.Fatal("DNS rule allows other ports")
		}
	}
	quota := lookup[*corev1.ResourceQuota](t, objs, c.Namespace, "luncur-tenant-budget")
	for name, want := range map[corev1.ResourceName]string{"requests.nvidia.com/gpu": "0", "count/poddisruptionbudgets.policy": "25", "count/applications.luncur.dev": "25", "count/releases.luncur.dev": "200", "pods": "50", "services.nodeports": "0", "services.loadbalancers": "0", "requests.cpu": "4", "limits.memory": "16Gi"} {
		got, ok := quota.Spec.Hard[name]
		if !ok || got.Cmp(resource.MustParse(want)) != 0 {
			t.Fatalf("quota %s: %s, want %s", name, got.String(), want)
		}
	}
	limits := lookup[*corev1.LimitRange](t, objs, c.Namespace, "luncur-tenant-defaults").Spec.Limits[0]
	for _, name := range []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory} {
		request, limit, max := limits.DefaultRequest[name], limits.Default[name], limits.Max[name]
		if request.Sign() <= 0 || request.Cmp(limit) > 0 || limit.Cmp(max) > 0 {
			t.Fatal("inconsistent container defaults", name)
		}
	}
}

func TestTenantRolesAndIndependentOperator(t *testing.T) {
	c := example()
	c.ViewerGroup, c.WriterGroup = "oidc:team-a-read", "oidc:team-a-write"
	a, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	other := c
	other.Namespace = "team-b"
	b, err := Objects(other)
	if err != nil {
		t.Fatal(err)
	}
	sys, name := c.OperatorNamespace, "lnt-"+c.Namespace
	dep := lookup[*appsv1.Deployment](t, a, sys, name)
	second := lookup[*appsv1.Deployment](t, b, sys, "lnt-"+other.Namespace)
	if reflect.DeepEqual(dep.Spec.Selector, second.Spec.Selector) || *dep.Spec.Replicas != 2 || dep.Spec.Template.Spec.ServiceAccountName != name {
		t.Fatal("tenant deployments are not independent")
	}
	lookup[*coordinationv1.Lease](t, a, sys, name)
	lease := lookup[*rbacv1.Role](t, a, sys, name)
	if len(lease.Rules) != 1 || !reflect.DeepEqual(lease.Rules[0].ResourceNames, []string{name}) ||
		!reflect.DeepEqual(lease.Rules[0].Verbs, []string{"get", "update"}) {
		t.Fatal("lease role is not scoped to the precreated lease")
	}
	lookup[*corev1.ServiceAccount](t, a, sys, name)
	args := dep.Spec.Template.Spec.Containers[0].Args
	for _, arg := range []string{"operator", "--namespace=" + c.Namespace, "--lease-namespace=" + sys, "--lease-name=" + name} {
		if !slices.Contains(args, arg) {
			t.Fatal("missing arg", arg)
		}
	}
	pdb := lookup[*policyv1.PodDisruptionBudget](t, a, sys, name)
	if pdb.Spec.MinAvailable.IntVal != 1 || !reflect.DeepEqual(pdb.Spec.Selector, dep.Spec.Selector) {
		t.Fatal("PDB targets wrong replicas")
	}
	ingress := lookup[*networkingv1.NetworkPolicy](t, a, sys, name)
	if !reflect.DeepEqual(ingress.Spec.PodSelector, *dep.Spec.Selector) || len(ingress.Spec.Ingress) != 0 {
		t.Fatal("operator metrics ingress not restricted")
	}

	for _, obj := range a {
		switch o := obj.(type) {
		case *rbacv1.Role:
			for _, r := range o.Rules {
				for _, value := range append(append(append([]string{}, r.APIGroups...), r.Resources...), r.Verbs...) {
					if value == "*" || value == "secrets" || value == "roles" || value == "rolebindings" || value == "impersonate" {
						t.Fatalf("excess privilege in role %s: %s", o.Name, value)
					}
				}
				if o.Name == viewerRole {
					for _, verb := range r.Verbs {
						if !slices.Contains([]string{"get", "list", "watch"}, verb) {
							t.Fatal("viewer has write access")
						}
					}
				}
			}
		case *rbacv1.RoleBinding:
			if len(o.Subjects) != 1 || o.RoleRef.Kind != "Role" {
				t.Fatal("unscoped role binding", o)
			}
			sub := o.Subjects[0]
			if sub.Kind == "Group" && (o.Namespace != c.Namespace ||
				(o.Name == viewerRole && sub.Name != c.ViewerGroup) ||
				(o.Name == writerRole && sub.Name != c.WriterGroup)) {
				t.Fatal("group boundary violation", o)
			}
			if sub.Kind == "ServiceAccount" && (sub.Name != name || sub.Namespace != sys) {
				t.Fatal("incorrect operator SA", o)
			}
		}
	}
	writer := lookup[*rbacv1.Role](t, a, c.Namespace, writerRole)
	for _, r := range writer.Rules {
		if slices.Contains(r.Resources, "releases") && (slices.Contains(r.Verbs, "patch") || slices.Contains(r.Verbs, "update")) {
			t.Fatal("writer can mutate immutable releases")
		}
	}
}

func TestTenantExplicitGPUQuota(t *testing.T) {
	c := example()
	c.GPUQuota = 4
	objs, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	q := lookup[*corev1.ResourceQuota](t, objs, c.Namespace, "luncur-tenant-budget")
	got := q.Spec.Hard["requests.nvidia.com/gpu"]
	if got.Cmp(resource.MustParse("4")) != 0 {
		t.Fatal("GPU budget not preserved")
	}
}

func TestTenantGatewayScopedAndOptIn(t *testing.T) {
	c := example()
	private, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	sys, name := c.OperatorNamespace, "lnt-"+c.Namespace
	inPrivate := lookup[*rbacv1.Role](t, private, c.Namespace, name)
	for _, r := range inPrivate.Rules {
		if slices.Contains(r.APIGroups, "gateway.networking.k8s.io") {
			t.Fatal("private role unexpectedly grants route access")
		}
	}
	if slices.Contains(lookup[*appsv1.Deployment](t, private, sys, name).Spec.Template.Spec.Containers[0].Args, "--gateway") {
		t.Fatal("private operator unexpectedly enables routes")
	}
	c.Gateway, c.GatewayNamespace, c.GatewayLabelKey, c.GatewayLabelValue = true, "kube-system", "app.kubernetes.io/name", "traefik"
	c.GatewayPorts = []int32{8080, 8443, 8080}
	objs, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	role := lookup[*rbacv1.Role](t, objs, c.Namespace, name)
	expected := rbacv1.PolicyRule{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get", "list", "watch", "create", "patch", "delete"}}
	if !reflect.DeepEqual(role.Rules[len(role.Rules)-1], expected) {
		t.Fatalf("incorrect route permission: %+v", role.Rules)
	}
	dep := lookup[*appsv1.Deployment](t, objs, sys, name)
	if !slices.Contains(dep.Spec.Template.Spec.Containers[0].Args, "--gateway") {
		t.Fatal("operator route reconciliation not enabled")
	}
	p := lookup[*networkingv1.NetworkPolicy](t, objs, c.Namespace, "luncur-tenant-gateway")
	if len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress ||
		!reflect.DeepEqual(p.Spec.PodSelector.MatchLabels, map[string]string{"app.kubernetes.io/managed-by": "luncur-native"}) ||
		len(p.Spec.Ingress) != 1 || len(p.Spec.Ingress[0].From) != 1 || len(p.Spec.Ingress[0].Ports) != 2 {
		t.Fatalf("unexpected policy: %+v", p.Spec)
	}
	peer := p.Spec.Ingress[0].From[0]
	if peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != c.GatewayNamespace ||
		peer.PodSelector.MatchLabels[c.GatewayLabelKey] != c.GatewayLabelValue || peer.IPBlock != nil {
		t.Fatalf("gateway selectors combined incorrectly: %+v", peer)
	}
	for i, port := range p.Spec.Ingress[0].Ports {
		if port.Port.IntVal != []int32{8080, 8443}[i] || *port.Protocol != corev1.ProtocolTCP || port.EndPort != nil {
			t.Fatalf("unexpected backend port: %+v", port)
		}
	}
	for _, roleName := range []string{viewerRole, writerRole} {
		r := lookup[*rbacv1.Role](t, objs, c.Namespace, roleName)
		for _, rule := range r.Rules {
			if slices.Contains(rule.APIGroups, "gateway.networking.k8s.io") {
				t.Fatal("team roles unexpectedly have direct Gateway rights")
			}
		}
	}
	q := lookup[*corev1.ResourceQuota](t, objs, c.Namespace, "luncur-tenant-budget")
	routeQuota := q.Spec.Hard["count/httproutes.gateway.networking.k8s.io"]
	if routeQuota.Cmp(resource.MustParse("25")) != 0 {
		t.Fatal("missing HTTPRoute quota")
	}
}

func TestTenantGatewayInvalidParameters(t *testing.T) {
	for _, modify := range []func(*Config){
		func(c *Config) { c.GatewayNamespace = c.Namespace },
		func(c *Config) { c.GatewayNamespace = "" },
		func(c *Config) { c.GatewayLabelKey = "" },
		func(c *Config) { c.GatewayLabelValue = "" },
		func(c *Config) { c.GatewayPorts = nil },
		func(c *Config) { c.GatewayPorts = []int32{-1} },
		func(c *Config) { c.GatewayPorts = []int32{65536} },
		func(c *Config) { c.Gateway = false },
	} {
		c := example()
		c.Gateway, c.GatewayNamespace, c.GatewayLabelKey, c.GatewayLabelValue, c.GatewayPorts = true, "kube-system", "app", "traefik", []int32{8080}
		modify(&c)
		if data, err := Render(c); err == nil || len(data) != 0 {
			t.Fatalf("unsafe gateway configuration accepted: %+v", c)
		}
	}
}

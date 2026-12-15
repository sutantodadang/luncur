package up

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"

	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/sutantodadang/luncur/internal/render"
)

func TestValidateGatewayProviderOptionsRequiresImmutableImages(t *testing.T) {
	proxy := "ghcr.io/example/seimbang@sha256:" + strings.Repeat("a", 64)
	controller := "ghcr.io/example/seimbang-controller@sha256:" + strings.Repeat("b", 64)
	if err := ValidateGatewayProviderOptions("seimbang", "./charts/seimbang", proxy, controller); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ provider, chart, proxy, controller string }{
		{"unknown", "", "", ""},
		{"seimbang", "", proxy, controller},
		{"seimbang", "chart", "ghcr.io/example/seimbang:latest", controller},
		{"traefik", "chart", proxy, controller},
	} {
		if err := ValidateGatewayProviderOptions(tc.provider, tc.chart, tc.proxy, tc.controller); err == nil {
			t.Fatalf("ValidateGatewayProviderOptions(%q, %q, %q, %q) succeeded", tc.provider, tc.chart, tc.proxy, tc.controller)
		}
	}
}

func TestResolveGatewayProviderDefaultsFreshAndPreservesInstalled(t *testing.T) {
	for _, tc := range []struct {
		name, requested, installed string
		existing                   bool
		want                       string
		wantErr                    bool
	}{
		{name: "fresh default", want: "seimbang"},
		{name: "explicit Traefik", requested: "traefik", want: "traefik"},
		{name: "preserve existing Traefik", installed: "traefik", existing: true, want: "traefik"},
		{name: "preserve existing Seimbang", installed: "seimbang", existing: true, want: "seimbang"},
		{name: "reject migration", requested: "seimbang", installed: "traefik", existing: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveGatewayProvider(tc.requested, tc.installed, tc.existing)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ResolveGatewayProvider() error = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Fatalf("ResolveGatewayProvider() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSeimbangReleaseDefaultsUsePublishedDigests(t *testing.T) {
	if SeimbangDefaultChart != "oci://ghcr.io/sutantodadang/charts/seimbang@sha256:62633811dcb47c3cb44547cffd104e64b0ca31fb8b6d4dd263d154bbefd2dfc3" {
		t.Fatalf("chart default = %q", SeimbangDefaultChart)
	}
	wantImages := []string{
		"ghcr.io/sutantodadang/seimbang@sha256:ca1665691c18650063d1ed8d302619261ce45714bb3118366fd64d95562c378b",
		"ghcr.io/sutantodadang/seimbang-controller@sha256:ba791c836f586e417966e6ade137e44b225621c89d823656e8bff3e7c05b5bc3",
	}
	gotImages := []string{SeimbangDefaultProxyImage, SeimbangDefaultControllerImage}
	for i, ref := range gotImages {
		if ref != wantImages[i] {
			t.Fatalf("release image default = %q, want %q", ref, wantImages[i])
		}
		if _, _, err := splitImageDigest(ref); err != nil {
			t.Fatalf("release image default %q is not digest-pinned: %v", ref, err)
		}
	}
}

func TestInstallSeimbangGatewayPinsImagesAndConfiguresTLS(t *testing.T) {
	r := &readyNodeRunner{nodes: []byte(`{"items":[{"spec":{},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`)}
	proxy := "ghcr.io/example/seimbang@sha256:" + strings.Repeat("a", 64)
	controller := "ghcr.io/example/seimbang-controller@sha256:" + strings.Repeat("b", 64)
	if err := InstallSeimbangGateway(r, "./charts/seimbang", "./kubeconfig", "1.2.3.4", proxy, controller); err != nil {
		t.Fatal(err)
	}
	joined := fmt.Sprint(r.cmds)
	for _, want := range []string{"helm", "upgrade", "--install", "--kubeconfig ./kubeconfig", "replicaCount=1", "service.type=LoadBalancer", `gateway.addresses=[{"type":"IPAddress","value":"1.2.3.4"}]`, "image.repository=ghcr.io/example/seimbang", "image.digest=sha256:" + strings.Repeat("a", 64), "controllerImage.digest=sha256:" + strings.Repeat("b", 64), "gateway.https.enabled=true", "gateway.https.certificateRef.name=" + SeimbangFallbackTLSSecret} {
		if !strings.Contains(joined, want) {
			t.Fatalf("install command missing %q: %v", want, r.cmds)
		}
	}
}

func TestInstallSeimbangGatewayCanStageAsClusterIP(t *testing.T) {
	r := &readyNodeRunner{nodes: []byte(`{"items":[{"spec":{},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`)}
	proxy := "ghcr.io/example/seimbang@sha256:" + strings.Repeat("a", 64)
	controller := "ghcr.io/example/seimbang-controller@sha256:" + strings.Repeat("b", 64)
	if err := InstallSeimbangGatewayWithServiceType(r, "./charts/seimbang", "./kubeconfig", "1.2.3.4", proxy, controller, "ClusterIP"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fmt.Sprint(r.cmds), "service.type=ClusterIP") {
		t.Fatalf("staged install command missing ClusterIP service: %+v", r.cmds)
	}
	if err := InstallSeimbangGatewayWithServiceType(r, "./charts/seimbang", "./kubeconfig", "1.2.3.4", proxy, controller, "NodePort"); err == nil {
		t.Fatal("unsupported service type succeeded")
	}
}

func TestInstallSeimbangGatewaySkipsPreinstalledCRDs(t *testing.T) {
	r := &readyNodeRunner{nodes: []byte(`{"items":[{"spec":{},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`)}
	proxy := "ghcr.io/example/seimbang@sha256:" + strings.Repeat("a", 64)
	controller := "ghcr.io/example/seimbang-controller@sha256:" + strings.Repeat("b", 64)
	if err := InstallSeimbangGateway(r, "./charts/seimbang", "./kubeconfig", "1.2.3.4", proxy, controller); err != nil {
		t.Fatal(err)
	}
	for _, command := range r.cmds {
		if len(command) == 0 || command[0] != "helm" {
			continue
		}
		for _, arg := range command {
			if arg == "--skip-crds" {
				return
			}
		}
	}
	t.Fatalf("Helm install must skip CRDs already applied by Luncur: %v", r.cmds)
}

type readyNodeRunner struct {
	cmds  [][]string
	nodes []byte
}

func (r *readyNodeRunner) Run(name string, args ...string) ([]byte, error) {
	r.cmds = append(r.cmds, append([]string{name}, args...))
	if name == "kubectl" && strings.Contains(strings.Join(args, " "), "get nodes") {
		return r.nodes, nil
	}
	return nil, nil
}

func TestInstallSeimbangGatewayUsesTwoReplicasOnTwoReadyNodes(t *testing.T) {
	r := &readyNodeRunner{nodes: []byte(`{"items":[{"spec":{},"status":{"conditions":[{"type":"Ready","status":"True"}]}},{"spec":{},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`)}
	proxy := "ghcr.io/example/seimbang@sha256:" + strings.Repeat("a", 64)
	controller := "ghcr.io/example/seimbang-controller@sha256:" + strings.Repeat("b", 64)
	if err := InstallSeimbangGateway(r, "./charts/seimbang", "./kubeconfig", "1.2.3.4", proxy, controller); err != nil {
		t.Fatal(err)
	}
	joined := fmt.Sprint(r.cmds)
	if !strings.Contains(joined, "replicaCount=2") {
		t.Fatalf("multi-node install did not request two replicas: %v", r.cmds)
	}
	if !strings.Contains(joined, `topologyKey":"kubernetes.io/hostname`) {
		t.Fatalf("multi-node install did not require pod separation: %v", r.cmds)
	}
}

func TestInstallSeimbangGatewayRejectsClusterWithoutReadyNodes(t *testing.T) {
	r := &readyNodeRunner{nodes: []byte(`{"items":[{"spec":{"unschedulable":true},"status":{"conditions":[{"type":"Ready","status":"True"}]}},{"spec":{},"status":{"conditions":[{"type":"Ready","status":"False"}]}}]}`)}
	proxy := "ghcr.io/example/seimbang@sha256:" + strings.Repeat("a", 64)
	controller := "ghcr.io/example/seimbang-controller@sha256:" + strings.Repeat("b", 64)
	if err := InstallSeimbangGateway(r, "./charts/seimbang", "./kubeconfig", "1.2.3.4", proxy, controller); err == nil {
		t.Fatal("install accepted cluster without a ready schedulable node")
	}
}

func TestEnsureGatewayAPICRDsInstallsPinnedStandardChannel(t *testing.T) {
	r := &fakeRunner{}
	if err := EnsureGatewayAPICRDs(r, "/etc/rancher/k3s/k3s.yaml"); err != nil {
		t.Fatal(err)
	}
	want := []string{"kubectl", "apply", "--server-side=true", "--kubeconfig", "/etc/rancher/k3s/k3s.yaml", "-f", "https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.0/standard-install.yaml"}
	if len(r.cmds) != 1 || strings.Join(r.cmds[0], " ") != strings.Join(want, " ") {
		t.Fatalf("commands = %#v, want %#v", r.cmds, [][]string{want})
	}
}

func TestSeimbangFallbackTLSObjectIsValidSecret(t *testing.T) {
	obj, err := SeimbangFallbackTLSObject()
	if err != nil {
		t.Fatal(err)
	}
	var secret struct {
		Type string            `json:"type"`
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(obj.JSON, &secret); err != nil {
		t.Fatal(err)
	}
	if obj.Kind != "Secret" || secret.Type != "kubernetes.io/tls" {
		t.Fatalf("object = %s %s", obj.Kind, secret.Type)
	}
	certPEM, _ := base64.StdEncoding.DecodeString(secret.Data["tls.crt"])
	keyPEM, _ := base64.StdEncoding.DecodeString(secret.Data["tls.key"])
	if _, err := x509.ParseCertificate(mustPEMCertificate(t, certPEM)); err != nil {
		t.Fatal(err)
	}
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
}

func mustPEMCertificate(t *testing.T, pemBytes []byte) []byte {
	t.Helper()
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		t.Fatal("invalid certificate PEM")
	}
	return block.Bytes
}

func TestIngressToGatewayPreservesHostPathBackendAndTLS(t *testing.T) {
	pathType := netv1.PathTypePrefix
	objects, err := IngressToGateway(netv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name: "api", Namespace: "apps",
			Annotations: map[string]string{
				"cert-manager.io/cluster-issuer":                        "luncur-le",
				"traefik.ingress.kubernetes.io/router.tls.certresolver": "le",
			},
		},
		Spec: netv1.IngressSpec{
			Rules: []netv1.IngressRule{{Host: "api.example.test", IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
				Path: "/", PathType: &pathType, Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "api", Port: netv1.ServiceBackendPort{Number: 8080}}},
			}}}}}},
			TLS: []netv1.IngressTLS{{Hosts: []string{"api.example.test"}, SecretName: "api-cert"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 2 || objects[0].Kind != "Gateway" || objects[1].Kind != "HTTPRoute" {
		t.Fatalf("objects = %#v", objects)
	}
	var gateway map[string]any
	if err := json.Unmarshal(objects[0].JSON, &gateway); err != nil {
		t.Fatal(err)
	}
	metadata := gateway["metadata"].(map[string]any)
	annotations := metadata["annotations"].(map[string]any)
	if annotations["cert-manager.io/cluster-issuer"] != "luncur-le" {
		t.Fatalf("Gateway cert-manager annotation = %#v", annotations)
	}
	if len(annotations) != 1 {
		t.Fatalf("unexpected annotations copied to Gateway: %#v", annotations)
	}
	listeners := gateway["spec"].(map[string]any)["listeners"].([]any)
	if len(listeners) != 2 {
		t.Fatalf("listeners = %#v", listeners)
	}
	var sawTLS bool
	for _, raw := range listeners {
		listener := raw.(map[string]any)
		if listener["protocol"] == "HTTPS" {
			sawTLS = true
			ref := listener["tls"].(map[string]any)["certificateRefs"].([]any)[0].(map[string]any)
			if ref["name"] != "api-cert" {
				t.Fatalf("certificate ref = %#v", ref)
			}
		}
	}
	if !sawTLS {
		t.Fatal("HTTPS listener missing")
	}
	var route map[string]any
	if err := json.Unmarshal(objects[1].JSON, &route); err != nil {
		t.Fatal(err)
	}
	spec := route["spec"].(map[string]any)
	if got := spec["hostnames"].([]any); len(got) != 1 || got[0] != "api.example.test" {
		t.Fatalf("hostnames = %#v", got)
	}
	rules := spec["rules"].([]any)
	backend := rules[0].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)
	if backend["name"] != "api" || backend["port"] != float64(8080) {
		t.Fatalf("backend = %#v", backend)
	}
}

func TestIngressToGatewayPreservesACMEChallengeRoute(t *testing.T) {
	pathType := netv1.PathTypePrefix
	objects, err := IngressToGateway(netv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: "luncur-acme", Namespace: "luncur-system"},
		Spec: netv1.IngressSpec{Rules: []netv1.IngressRule{{Host: "app.example.test", IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
			Path: "/.well-known/acme-challenge/", PathType: &pathType,
			Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "luncur", Port: netv1.ServiceBackendPort{Number: 80}}},
		}}}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var route struct {
		Spec struct {
			Hostnames []string `json:"hostnames"`
			Rules     []struct {
				Matches []struct {
					Path struct {
						Type  string `json:"type"`
						Value string `json:"value"`
					} `json:"path"`
				} `json:"matches"`
				BackendRefs []struct {
					Name string `json:"name"`
					Port int    `json:"port"`
				} `json:"backendRefs"`
			} `json:"rules"`
		} `json:"spec"`
	}
	if len(objects) != 2 || objects[1].Kind != "HTTPRoute" {
		t.Fatalf("objects = %#v", objects)
	}
	if err := json.Unmarshal(objects[1].JSON, &route); err != nil {
		t.Fatal(err)
	}
	if len(route.Spec.Hostnames) != 1 || route.Spec.Hostnames[0] != "app.example.test" {
		t.Fatalf("hostnames = %#v", route.Spec.Hostnames)
	}
	if len(route.Spec.Rules) != 1 || len(route.Spec.Rules[0].Matches) != 1 || len(route.Spec.Rules[0].BackendRefs) != 1 {
		t.Fatalf("rules = %#v", route.Spec.Rules)
	}
	match := route.Spec.Rules[0].Matches[0].Path
	backend := route.Spec.Rules[0].BackendRefs[0]
	if match.Type != "PathPrefix" || match.Value != "/.well-known/acme-challenge/" || backend.Name != "luncur" || backend.Port != 80 {
		t.Fatalf("challenge route = %#v", route.Spec.Rules[0])
	}
}

func TestIngressToGatewayRejectsImplementationSpecificPath(t *testing.T) {
	pathType := netv1.PathTypeImplementationSpecific
	_, err := IngressToGateway(netv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "apps"},
		Spec: netv1.IngressSpec{Rules: []netv1.IngressRule{{IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
			Path: "/", PathType: &pathType, Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "api", Port: netv1.ServiceBackendPort{Number: 80}}},
		}}}}}}},
	})
	if err == nil {
		t.Fatal("expected unsupported path type error")
	}
}

func TestIngressToGatewayRejectsHostRulesWithDifferentBackends(t *testing.T) {
	pathType := netv1.PathTypePrefix
	backend := func(name string) *netv1.HTTPIngressRuleValue {
		return &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
			Path: "/", PathType: &pathType,
			Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: name, Port: netv1.ServiceBackendPort{Number: 80}}},
		}}}
	}
	_, err := IngressToGateway(netv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: "multi", Namespace: "apps"},
		Spec: netv1.IngressSpec{Rules: []netv1.IngressRule{
			{Host: "one.example.test", IngressRuleValue: netv1.IngressRuleValue{HTTP: backend("one")}},
			{Host: "two.example.test", IngressRuleValue: netv1.IngressRuleValue{HTTP: backend("two")}},
		}},
	})
	if err == nil {
		t.Fatal("expected distinct host backends to be rejected")
	}
}

func TestIngressToGatewayPreservesDefaultBackend(t *testing.T) {
	objects, err := IngressToGateway(netv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: "apps"},
		Spec:       netv1.IngressSpec{DefaultBackend: &netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "web", Port: netv1.ServiceBackendPort{Name: "http"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var route map[string]any
	if err := json.Unmarshal(objects[1].JSON, &route); err != nil {
		t.Fatal(err)
	}
	rules := route["spec"].(map[string]any)["rules"].([]any)
	backend := rules[0].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)
	if backend["name"] != "web" || backend["port"] != "http" {
		t.Fatalf("backend = %#v", backend)
	}
}

func TestWeightedHTTPRouteUsesStandardBackendWeights(t *testing.T) {
	route := render.Object{Kind: "HTTPRoute", JSON: []byte(`{"apiVersion":"gateway.networking.k8s.io/v1","kind":"HTTPRoute","metadata":{"name":"api"},"spec":{"rules":[{"backendRefs":[{"name":"api","port":80,"weight":1}]}]}}`)}
	weighted, err := WeightedHTTPRoute(route, "api", "api-canary", 25)
	if err != nil {
		t.Fatal(err)
	}
	var object struct {
		Spec struct {
			Rules []struct {
				BackendRefs []struct {
					Name   string `json:"name"`
					Weight int    `json:"weight"`
				} `json:"backendRefs"`
			} `json:"rules"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(weighted.JSON, &object); err != nil {
		t.Fatal(err)
	}
	refs := object.Spec.Rules[0].BackendRefs
	if len(refs) != 2 || refs[0].Name != "api" || refs[0].Weight != 75 || refs[1].Name != "api-canary" || refs[1].Weight != 25 {
		t.Fatalf("backendRefs = %#v", refs)
	}
}

package up

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
	"time"

	"crypto/sha256"

	netv1 "k8s.io/api/networking/v1"

	"github.com/sutantodadang/luncur/internal/render"
)

const seimbangGatewayClass = "seimbang"
const SeimbangFallbackTLSSecret = "seimbang-fallback-tls"
const GatewayAPIStandardInstallURL = "https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.0/standard-install.yaml"
const DefaultGatewayProvider = "seimbang"
const SeimbangDefaultChart = "oci://ghcr.io/sutantodadang/charts/seimbang@sha256:1559af3537d402389a4d7fec369dcbad6fc4d639059352e9361bbd5c892622ca"
const SeimbangDefaultProxyImage = "ghcr.io/sutantodadang/seimbang@sha256:3f89ce6bf1021a48219e0ff1dde34a50d2fbbe5c0c753ca1ca1d7db2c04b5ff9"
const SeimbangDefaultControllerImage = "ghcr.io/sutantodadang/seimbang-controller@sha256:e519feace36864c8103f0ad29da6def315f02c6a8342fde1573a210069e99648"

// ResolveGatewayProvider chooses Seimbang for new installs and keeps any
// installed provider unless the operator requests an unsupported migration.
func ResolveGatewayProvider(requested, installed string, existingInstall bool) (string, error) {
	if existingInstall {
		if requested != "" && requested != installed {
			return "", fmt.Errorf("installed gateway provider is %s; up preserves it (gateway migration requires a separate cutover)", installed)
		}
		return installed, nil
	}
	if requested == "" {
		return DefaultGatewayProvider, nil
	}
	return requested, nil
}

// EnsureGatewayAPICRDs installs the pinned standard API used by Seimbang.
func EnsureGatewayAPICRDs(r Runner, kubeconfig string) error {
	args := []string{"apply", "--server-side=true", "--kubeconfig", kubeconfig, "-f", GatewayAPIStandardInstallURL}
	if out, err := r.Run("kubectl", args...); err != nil {
		return fmt.Errorf("install Gateway API v1.6.0 CRDs: %v\n%s", err, out)
	}
	return nil
}

func ValidateGatewayProviderOptions(provider, chart, proxyImage, controllerImage string) error {
	if provider != "" && provider != "traefik" && provider != "seimbang" {
		return fmt.Errorf("--gateway-provider must be traefik or seimbang")
	}
	if provider != "seimbang" {
		if chart != "" || proxyImage != "" || controllerImage != "" {
			return fmt.Errorf("--seimbang-chart and Seimbang images require --gateway-provider seimbang")
		}
		return nil
	}
	if chart == "" {
		return fmt.Errorf("--gateway-provider seimbang requires --seimbang-chart")
	}
	if _, _, err := splitImageDigest(proxyImage); err != nil {
		return fmt.Errorf("--seimbang-image: %w", err)
	}
	if _, _, err := splitImageDigest(controllerImage); err != nil {
		return fmt.Errorf("--seimbang-controller-image: %w", err)
	}
	return nil
}

// InstallSeimbangGateway installs chart with immutable image digests.
func InstallSeimbangGateway(r Runner, chart, kubeconfig, address, proxyImage, controllerImage string) error {
	return InstallSeimbangGatewayWithServiceType(r, chart, kubeconfig, address, proxyImage, controllerImage, "LoadBalancer")
}

func InstallSeimbangGatewayWithServiceType(r Runner, chart, kubeconfig, address, proxyImage, controllerImage, serviceType string) error {
	if serviceType != "ClusterIP" && serviceType != "LoadBalancer" {
		return fmt.Errorf("seimbang service type must be ClusterIP or LoadBalancer")
	}
	proxyRepo, proxyDigest, err := splitImageDigest(proxyImage)
	if err != nil {
		return fmt.Errorf("proxy image: %w", err)
	}
	controllerRepo, controllerDigest, err := splitImageDigest(controllerImage)
	if err != nil {
		return fmt.Errorf("controller image: %w", err)
	}
	if strings.TrimSpace(chart) == "" {
		return fmt.Errorf("--seimbang-chart is required")
	}
	nodeList, err := r.Run("kubectl", "--kubeconfig", kubeconfig, "get", "nodes", "-o", "json")
	if err != nil {
		return fmt.Errorf("inspect K3s nodes for Seimbang topology: %v\n%s", err, nodeList)
	}
	replicas, err := seimbangReplicaCount(nodeList)
	if err != nil {
		return fmt.Errorf("determine Seimbang topology: %w", err)
	}
	args := []string{
		"upgrade", "--install", "--skip-crds", "seimbang", chart,
		"--namespace", "seimbang-system", "--create-namespace", "--wait", "--timeout", "5m", "--kubeconfig", kubeconfig,
		"--set", fmt.Sprintf("replicaCount=%d", replicas),
		"--set-string", "service.type=" + serviceType,
		"--set-string", "image.repository=" + proxyRepo,
		"--set-string", "image.digest=" + proxyDigest,
		"--set-string", "controllerImage.repository=" + controllerRepo,
		"--set-string", "controllerImage.digest=" + controllerDigest,
		"--set-string", "controller.secretNamespaces[0]=seimbang-system",
		"--set-string", "controller.secretNamespaces[1]=luncur-system",
		"--set-json", `gateway.addresses=[{"type":"IPAddress","value":"` + address + `"}]`,
		"--set", "gateway.https.enabled=true",
		"--set-string", "gateway.https.certificateRef.name=" + SeimbangFallbackTLSSecret,
	}
	if replicas > 1 {
		args = append(args, "--set-json", `affinity={"podAntiAffinity":{"requiredDuringSchedulingIgnoredDuringExecution":[{"labelSelector":{"matchLabels":{"app.kubernetes.io/name":"seimbang","app.kubernetes.io/instance":"seimbang"}},"topologyKey":"kubernetes.io/hostname"}]}}`)
	}
	if out, err := r.Run("helm", args...); err != nil {
		return fmt.Errorf("install Seimbang chart: %v\n%s", err, out)
	}
	return nil
}

func seimbangReplicaCount(nodeList []byte) (int, error) {
	var nodes struct {
		Items []struct {
			Spec struct {
				Unschedulable bool `json:"unschedulable"`
			} `json:"spec"`
			Status struct {
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(nodeList, &nodes); err != nil {
		return 0, fmt.Errorf("decode kubectl node list: %w", err)
	}
	ready := 0
	for _, node := range nodes.Items {
		if node.Spec.Unschedulable {
			continue
		}
		for _, condition := range node.Status.Conditions {
			if condition.Type == "Ready" && condition.Status == "True" {
				ready++
				break
			}
		}
	}
	if ready == 0 {
		return 0, fmt.Errorf("cluster has no Ready schedulable nodes")
	}
	if ready > 1 {
		return 2, nil
	}
	return 1, nil
}

func splitImageDigest(ref string) (string, string, error) {
	repo, digest, ok := strings.Cut(ref, "@sha256:")
	if !ok || repo == "" || len(digest) != sha256.Size*2 {
		return "", "", fmt.Errorf("must use repository@sha256:<64 hex characters>")
	}
	for _, c := range digest {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", "", fmt.Errorf("must use lowercase SHA-256 digest")
		}
	}
	return repo, "sha256:" + digest, nil
}

// SeimbangFallbackTLSObject creates a non-public fallback certificate. Route
// certificates with matching SNI take precedence over this listener default.
func SeimbangFallbackTLSObject() (render.Object, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return render.Object{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return render.Object{}, err
	}
	now := time.Now()
	template := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "seimbang-fallback.invalid"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		DNSNames:              []string{"seimbang-fallback.invalid"},
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		return render.Object{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return render.Object{}, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	secret := map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]any{"name": SeimbangFallbackTLSSecret, "namespace": "seimbang-system", "labels": map[string]string{"app.kubernetes.io/managed-by": "luncur"}},
		"type":     "kubernetes.io/tls",
		"data":     map[string]string{"tls.crt": base64.StdEncoding.EncodeToString(certPEM), "tls.key": base64.StdEncoding.EncodeToString(keyPEM)},
	}
	b, err := json.Marshal(secret)
	if err != nil {
		return render.Object{}, err
	}
	return render.Object{Kind: "Secret", JSON: b}, nil
}

// IngressToGateway maps Luncur-owned Ingress rules to standard Gateway API
// resources. It preserves host, path, backend port, and TLS Secret references.
func IngressToGateway(ing netv1.Ingress) ([]render.Object, error) {
	if len(ing.Spec.Rules) > 1 {
		first := ing.Spec.Rules[0]
		for _, rule := range ing.Spec.Rules[1:] {
			if first.Host == "" || rule.Host == "" || !sameIngressPaths(first.HTTP, rule.HTTP) {
				return nil, fmt.Errorf("ingress %s/%s has host rules that cannot share one HTTPRoute", ing.Namespace, ing.Name)
			}
		}
	}
	if ing.Spec.DefaultBackend != nil && len(ing.Spec.Rules) != 0 {
		return nil, fmt.Errorf("ingress %s/%s mixes default backend with host rules", ing.Namespace, ing.Name)
	}
	type listener struct {
		name, protocol, hostname, secret string
	}
	listeners := make([]listener, 0, len(ing.Spec.Rules)+len(ing.Spec.TLS))
	listenerRefs := map[string]string{}
	addListener := func(protocol, hostname, secret string) string {
		key := protocol + "\x00" + hostname + "\x00" + secret
		if name, ok := listenerRefs[key]; ok {
			return name
		}
		name := fmt.Sprintf("%s-%d", map[string]string{"HTTP": "http", "HTTPS": "https"}[protocol], len(listeners))
		listenerRefs[key] = name
		listeners = append(listeners, listener{name: name, protocol: protocol, hostname: hostname, secret: secret})
		return name
	}

	for _, rule := range ing.Spec.Rules {
		addListener("HTTP", rule.Host, "")
	}
	for _, tls := range ing.Spec.TLS {
		if tls.SecretName == "" {
			return nil, fmt.Errorf("ingress %s/%s has TLS hosts without a Secret", ing.Namespace, ing.Name)
		}
		if len(tls.Hosts) == 0 {
			addListener("HTTPS", "", tls.SecretName)
		}
		for _, host := range tls.Hosts {
			addListener("HTTPS", host, tls.SecretName)
		}
	}
	if len(listeners) == 0 {
		addListener("HTTP", "", "")
	}

	labels := make(map[string]string, len(ing.Labels)+1)
	for key, value := range ing.Labels {
		labels[key] = value
	}
	labels["app.kubernetes.io/managed-by"] = "luncur"
	gatewayMetadata := map[string]any{"name": ing.Name, "namespace": ing.Namespace, "labels": labels}
	if issuer := ing.Annotations["cert-manager.io/cluster-issuer"]; issuer != "" {
		gatewayMetadata["annotations"] = map[string]string{"cert-manager.io/cluster-issuer": issuer}
	}
	listenerSpecs := make([]any, 0, len(listeners))
	parentRefs := make([]any, 0, len(listeners))
	for _, l := range listeners {
		item := map[string]any{
			"name": l.name, "port": 80, "protocol": "HTTP",
			"allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "All"}},
		}
		if l.protocol == "HTTPS" {
			item["port"] = 443
			item["protocol"] = "HTTPS"
			item["tls"] = map[string]any{
				"mode":            "Terminate",
				"certificateRefs": []any{map[string]any{"kind": "Secret", "name": l.secret}},
			}
		}
		if l.hostname != "" {
			item["hostname"] = l.hostname
		}
		listenerSpecs = append(listenerSpecs, item)
		parentRefs = append(parentRefs, map[string]any{"name": ing.Name, "sectionName": l.name})
	}

	rules := make([]any, 0)
	hostnames := make([]string, 0, len(ing.Spec.Rules))
	seenHosts := map[string]bool{}
	for _, rule := range ing.Spec.Rules {
		if rule.Host != "" && !seenHosts[rule.Host] {
			seenHosts[rule.Host] = true
			hostnames = append(hostnames, rule.Host)
		}
		if rule.HTTP == nil {
			continue
		}
		for _, path := range rule.HTTP.Paths {
			if path.Backend.Service == nil {
				return nil, fmt.Errorf("ingress %s/%s uses unsupported resource backend", ing.Namespace, ing.Name)
			}
			matchType := "PathPrefix"
			if path.PathType != nil {
				switch *path.PathType {
				case netv1.PathTypePrefix:
				case netv1.PathTypeExact:
					matchType = "Exact"
				default:
					return nil, fmt.Errorf("ingress %s/%s uses unsupported path type %q", ing.Namespace, ing.Name, *path.PathType)
				}
			}
			pathValue := path.Path
			if pathValue == "" {
				pathValue = "/"
			}
			backend := map[string]any{"name": path.Backend.Service.Name, "weight": 1}
			if path.Backend.Service.Port.Number != 0 {
				backend["port"] = path.Backend.Service.Port.Number
			} else if path.Backend.Service.Port.Name != "" {
				backend["port"] = path.Backend.Service.Port.Name
			} else {
				return nil, fmt.Errorf("ingress %s/%s has backend without port", ing.Namespace, ing.Name)
			}
			rules = append(rules, map[string]any{
				"matches":     []any{map[string]any{"path": map[string]any{"type": matchType, "value": pathValue}}},
				"backendRefs": []any{backend},
			})
		}
	}
	if ing.Spec.DefaultBackend != nil {
		if ing.Spec.DefaultBackend.Service == nil {
			return nil, fmt.Errorf("ingress %s/%s uses unsupported default resource backend", ing.Namespace, ing.Name)
		}
		service := ing.Spec.DefaultBackend.Service
		backend := map[string]any{"name": service.Name, "weight": 1}
		if service.Port.Number != 0 {
			backend["port"] = service.Port.Number
		} else if service.Port.Name != "" {
			backend["port"] = service.Port.Name
		} else {
			return nil, fmt.Errorf("ingress %s/%s has default backend without port", ing.Namespace, ing.Name)
		}
		rules = append(rules, map[string]any{"backendRefs": []any{backend}})
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("ingress %s/%s has no supported HTTP paths", ing.Namespace, ing.Name)
	}

	routeSpec := map[string]any{"parentRefs": parentRefs, "rules": rules}
	if len(hostnames) != 0 {
		routeSpec["hostnames"] = hostnames
	}
	objects := []any{
		map[string]any{
			"apiVersion": "gateway.networking.k8s.io/v1", "kind": "Gateway",
			"metadata": gatewayMetadata,
			"spec":     map[string]any{"gatewayClassName": seimbangGatewayClass, "listeners": listenerSpecs},
		},
		map[string]any{
			"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
			"metadata": map[string]any{"name": ing.Name, "namespace": ing.Namespace, "labels": labels},
			"spec":     routeSpec,
		},
	}
	out := make([]render.Object, 0, len(objects))
	for _, object := range objects {
		b, err := json.Marshal(object)
		if err != nil {
			return nil, err
		}
		kind := "Gateway"
		if object.(map[string]any)["kind"] == "HTTPRoute" {
			kind = "HTTPRoute"
		}
		out = append(out, render.Object{Kind: kind, JSON: b})
	}
	return out, nil
}

func sameIngressPaths(left, right *netv1.HTTPIngressRuleValue) bool {
	if left == nil || right == nil || len(left.Paths) != len(right.Paths) {
		return false
	}
	for i, a := range left.Paths {
		b := right.Paths[i]
		if a.Path != b.Path || a.PathType == nil || b.PathType == nil || *a.PathType != *b.PathType ||
			a.Backend.Service == nil || b.Backend.Service == nil ||
			a.Backend.Service.Name != b.Backend.Service.Name || a.Backend.Service.Port != b.Backend.Service.Port {
			return false
		}
	}
	return true
}

// WeightedHTTPRoute returns a Gateway API route whose backendRefs split
// traffic between stable and canary Services by percentage.
func WeightedHTTPRoute(route render.Object, stable, canary string, weight int) (render.Object, error) {
	if route.Kind != "HTTPRoute" || stable == "" || canary == "" || weight < 0 || weight > 100 {
		return render.Object{}, fmt.Errorf("invalid weighted HTTPRoute input")
	}
	var object map[string]any
	if err := json.Unmarshal(route.JSON, &object); err != nil {
		return render.Object{}, err
	}
	spec, ok := object["spec"].(map[string]any)
	if !ok {
		return render.Object{}, fmt.Errorf("HTTPRoute has no spec")
	}
	rules, ok := spec["rules"].([]any)
	if !ok || len(rules) == 0 {
		return render.Object{}, fmt.Errorf("HTTPRoute has no rules")
	}
	for _, raw := range rules {
		rule, ok := raw.(map[string]any)
		if !ok {
			return render.Object{}, fmt.Errorf("HTTPRoute rule has invalid shape")
		}
		rule["backendRefs"] = []any{
			map[string]any{"name": stable, "port": 80, "weight": 100 - weight},
			map[string]any{"name": canary, "port": 80, "weight": weight},
		}
	}
	b, err := json.Marshal(object)
	if err != nil {
		return render.Object{}, err
	}
	route.JSON = b
	return route, nil
}

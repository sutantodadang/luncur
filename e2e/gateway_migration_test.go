//go:build e2e

package e2e

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/gatewaymigration"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/up"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// TestTraefikToSeimbangK3sMigration exercises the real Helm charts, K3s
// ServiceLB ownership, Gateway API readiness, HTTP/HTTPS host routing, and
// manual rollback. Run only against a disposable single-node K3s cluster with
// LUNCUR_K3S_MIGRATION_TEST=1 and KUBECONFIG explicitly set.
func TestTraefikToSeimbangK3sMigration(t *testing.T) {
	if os.Getenv("LUNCUR_K3S_MIGRATION_TEST") != "1" {
		t.Skip("set LUNCUR_K3S_MIGRATION_TEST=1 only for a disposable K3s cluster")
	}
	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		t.Fatal("KUBECONFIG must point at the disposable K3s cluster")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	runner := up.ExecRunner{}
	kc, err := kube.New(kubeconfig)
	if err != nil {
		t.Fatalf("create Kubernetes client: %v", err)
	}
	if _, exists, err := kc.DeploymentGatewayProvider(ctx); err != nil {
		t.Fatal(err)
	} else if exists {
		t.Fatal("refuse cluster that already has Luncur installed")
	}
	if err := waitMigrationFixtureTraefik(ctx, kc); err != nil {
		t.Fatal(err)
	}
	apiReady, err := kc.GatewayMigrationGatewayAPIReady(ctx)
	if err != nil {
		t.Fatalf("check Gateway API CRDs: %v", err)
	}
	if !apiReady {
		if err := up.EnsureGatewayAPICRDs(runner, kubeconfig); err != nil {
			t.Fatalf("install Gateway API v1.6.0 CRDs: %v", err)
		}
	}
	if exists, err := kc.GatewayMigrationSeimbangNamespaceExists(ctx); err != nil {
		t.Fatal(err)
	} else if exists {
		t.Fatal("refuse cluster with pre-existing seimbang-system namespace")
	}
	if err := kc.GatewayMigrationWaitServiceLB(ctx, "kube-system", "traefik", true, time.Second); err != nil {
		t.Fatalf("wait for Traefik ServiceLB: %v", err)
	}

	suffix := fmt.Sprintf("%x", time.Now().UnixNano())
	namespace := "luncur-mig-" + suffix
	host := "web-" + suffix + ".test"
	panelHTTPHost := "panel-" + suffix + ".test"
	panelTLSHost := "server-" + suffix + ".test"
	rootPool, tlsSecret := migrationTestTLSSecret(t, namespace, host, panelTLSHost)
	httpPort := migrationProbePort(t, "LUNCUR_K3S_MIGRATION_HTTP_PORT", "80")
	httpsPort := migrationProbePort(t, "LUNCUR_K3S_MIGRATION_HTTPS_PORT", "443")
	probe := migrationHostProbe(rootPool, httpPort, httpsPort)
	stateDir := t.TempDir() + "/gateway-migration"
	service := &gatewaymigration.Service{
		Cluster: kc, Installer: migrationChartInstaller{runner: runner, kubeconfig: kubeconfig},
		Probe: probe, Image: "busybox:1.36", Poll: time.Second,
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cleanupCancel()
		if _, err := os.Stat(stateDir + "/snapshot.json"); err == nil {
			if rollbackErr := service.Rollback(cleanupCtx, stateDir); rollbackErr != nil {
				t.Errorf("safety rollback cleanup: %v", rollbackErr)
			}
		}
		_ = kc.DeleteObject(cleanupCtx, "", "Namespace", namespace)
		_ = kc.DeleteObject(cleanupCtx, "", "Namespace", "luncur-system")
	})
	if err := kc.EnsureNamespace(ctx, "luncur-system"); err != nil {
		t.Fatal(err)
	}
	if err := kc.EnsureNamespace(ctx, namespace); err != nil {
		t.Fatal(err)
	}
	objects := migrationFixtureObjects(t, namespace, host, tlsSecret)
	if err := kc.Apply(ctx, namespace, objects); err != nil {
		t.Fatalf("apply disposable app resources: %v", err)
	}
	if err := kc.Apply(ctx, "luncur-system", migrationLuncurObjects(t, panelHTTPHost, panelTLSHost, tlsSecret)); err != nil {
		t.Fatalf("apply disposable Luncur panel resources: %v", err)
	}
	if err := kc.GatewayMigrationWaitDeployment(ctx, "luncur-system", "luncur", time.Second); err != nil {
		t.Fatalf("wait for disposable Luncur Deployment: %v", err)
	}
	if err := kc.GatewayMigrationWaitDeployment(ctx, namespace, "web", time.Second); err != nil {
		t.Fatalf("wait for sample app: %v", err)
	}
	plan, err := gatewaymigration.ReadInventory(ctx, kc, "busybox:1.36")
	if err != nil {
		t.Fatalf("read migration inventory: %v", err)
	}
	built := gatewaymigration.BuildPlan(plan)
	if len(built.Blockers) != 0 {
		t.Fatalf("disposable migration preflight blockers: %v", built.Blockers)
	}
	if exists, err := kc.GatewayMigrationSeimbangNamespaceExists(ctx); err != nil || exists {
		t.Fatalf("read-only preflight created or found seimbang-system: exists=%v err=%v", exists, err)
	}
	traefikType, _, err := kc.GatewayMigrationTraefikService(ctx)
	if err != nil || traefikType != "LoadBalancer" {
		t.Fatalf("read-only preflight changed Traefik Service: type=%q err=%v", traefikType, err)
	}
	for _, target := range built.Probes {
		deadline := time.Now().Add(2 * time.Minute)
		for {
			status, probeErr := probe(ctx, "127.0.0.1", target)
			if probeErr == nil && status == http.StatusOK {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Traefik baseline probe %s %s: status=%d err=%v", target.Host, target.Path, status, probeErr)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}

	if err := service.Migrate(ctx, stateDir); err != nil {
		t.Fatalf("same-IP Traefik to Seimbang migration: %v", err)
	}
	snapshot, err := gatewaymigration.LoadSnapshot(stateDir)
	if err != nil || snapshot.Phase != gatewaymigration.PhaseCommitted {
		t.Fatalf("migration snapshot phase=%s err=%v", snapshot.Phase, err)
	}
	provider, exists, err := kc.DeploymentGatewayProvider(ctx)
	if err != nil || !exists || provider != "seimbang" {
		t.Fatalf("provider after cutover=%q exists=%v err=%v", provider, exists, err)
	}
	serviceType, _, _, err := kc.GatewayMigrationService(ctx, "seimbang-system", "seimbang-seimbang")
	if err != nil || serviceType != "LoadBalancer" {
		t.Fatalf("Seimbang Service type=%q err=%v", serviceType, err)
	}
	for _, target := range built.Probes {
		if status, err := probe(ctx, "127.0.0.1", target); err != nil || status != http.StatusOK {
			t.Fatalf("Seimbang routed probe %s %s: status=%d err=%v", target.Host, target.Path, status, err)
		}
	}

	rollbackService := &gatewaymigration.Service{
		Cluster: kc, Installer: migrationChartInstaller{runner: runner, kubeconfig: kubeconfig},
		Probe: probe, Image: "busybox:1.36", Poll: time.Second,
	}
	if err := rollbackService.Rollback(ctx, stateDir); err != nil {
		t.Fatalf("manual rollback to Traefik: %v", err)
	}
	service = rollbackService
	provider, exists, err = kc.DeploymentGatewayProvider(ctx)
	if err != nil || !exists || provider != "traefik" {
		t.Fatalf("provider after rollback=%q exists=%v err=%v", provider, exists, err)
	}
	serviceType, _, _, err = kc.GatewayMigrationService(ctx, "kube-system", "traefik")
	if err != nil || serviceType != "LoadBalancer" {
		t.Fatalf("Traefik Service type after rollback=%q err=%v", serviceType, err)
	}
	if err := kc.GatewayMigrationWaitServiceLB(ctx, "kube-system", "traefik", true, time.Second); err != nil {
		t.Fatalf("Traefik ServiceLB not restored: %v", err)
	}
	for _, target := range built.Probes {
		if status, err := probe(ctx, "127.0.0.1", target); err != nil || status != http.StatusOK {
			t.Fatalf("restored Traefik probe %s %s: status=%d err=%v", target.Host, target.Path, status, err)
		}
	}

	automaticProbe := func(ctx context.Context, address string, target gatewaymigration.ProbeTarget) (int, error) {
		provider, exists, err := kc.DeploymentGatewayProvider(ctx)
		if err == nil && exists && provider == "seimbang" {
			return http.StatusServiceUnavailable, nil
		}
		return probe(ctx, address, target)
	}
	stateDir = t.TempDir() + "/gateway-migration-auto-rollback"
	service = &gatewaymigration.Service{
		Cluster: kc, Installer: migrationChartInstaller{runner: runner, kubeconfig: kubeconfig},
		Probe: automaticProbe, Image: "busybox:1.36", Poll: 100 * time.Millisecond, ProbeTimeout: 5 * time.Second,
	}
	if err := service.Migrate(ctx, stateDir); err == nil || !strings.Contains(err.Error(), "automatic rollback completed") {
		t.Fatalf("injected post-cutover probe failure did not complete automatic rollback: %v", err)
	}
	snapshot, err = gatewaymigration.LoadSnapshot(stateDir)
	if err != nil || snapshot.Phase != gatewaymigration.PhaseRolledBack {
		t.Fatalf("automatic rollback snapshot phase=%s err=%v", snapshot.Phase, err)
	}
	provider, exists, err = kc.DeploymentGatewayProvider(ctx)
	if err != nil || !exists || provider != "traefik" {
		t.Fatalf("provider after automatic rollback=%q exists=%v err=%v", provider, exists, err)
	}
	serviceType, _, _, err = kc.GatewayMigrationService(ctx, "kube-system", "traefik")
	if err != nil || serviceType != "LoadBalancer" {
		t.Fatalf("Traefik Service type after automatic rollback=%q err=%v", serviceType, err)
	}
	for _, target := range built.Probes {
		if status, err := probe(ctx, "127.0.0.1", target); err != nil || status != http.StatusOK {
			t.Fatalf("automatic rollback Traefik probe %s %s: status=%d err=%v", target.Host, target.Path, status, err)
		}
	}
	ingresses, err := kc.GatewayMigrationIngresses(ctx)
	if err != nil {
		t.Fatalf("read retained Ingress resources after rollback: %v", err)
	}
	retained := false
	for _, ingress := range ingresses {
		if ingress.Namespace == namespace && ingress.Name == "web" {
			retained = true
		}
	}
	if !retained {
		t.Fatal("rollback removed original application Ingress")
	}
}

func waitMigrationFixtureTraefik(ctx context.Context, kc *kube.Client) error {
	for {
		serviceType, address, err := kc.GatewayMigrationTraefikService(ctx)
		if err == nil && serviceType == "LoadBalancer" && net.ParseIP(address) != nil {
			return nil
		}
		if err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for K3s Traefik installation: %w", ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func migrationTestTLSSecret(t *testing.T, namespace string, hosts ...string) (*x509.CertPool, render.Object) {
	t.Helper()
	if len(hosts) == 0 {
		t.Fatal("migration test TLS certificate needs at least one host")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          bigSerial(t),
		Subject:               pkix.Name{CommonName: hosts[0]},
		DNSNames:              hosts,
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	secret := corev1.Secret{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: "web-tls", Namespace: namespace},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: certPEM, corev1.TLSPrivateKeyKey: keyPEM},
	}
	data, err := json.Marshal(secret)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return pool, render.Object{Kind: "Secret", JSON: data}
}

func bigSerial(t *testing.T) *big.Int {
	t.Helper()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	return serial
}

func migrationFixtureObjects(t *testing.T, namespace, host string, secret render.Object) []render.Object {
	t.Helper()
	pathType := netv1.PathTypePrefix
	className := "traefik"
	deployment := map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "web", "namespace": namespace},
		"spec": map[string]any{
			"replicas": 1,
			"selector": map[string]any{"matchLabels": map[string]string{"app": "web"}},
			"template": map[string]any{"metadata": map[string]any{"labels": map[string]string{"app": "web"}}, "spec": map[string]any{
				"containers": []any{map[string]any{"name": "web", "image": "nginx:alpine", "ports": []any{map[string]any{"containerPort": 80}}}},
			}},
		},
	}
	service := corev1.Service{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}, ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: namespace}, Spec: corev1.ServiceSpec{
		Selector: map[string]string{"app": "web"}, Ports: []corev1.ServicePort{{Name: "http", Port: 80, TargetPort: intstr.FromInt32(80)}},
	}}
	ingress := netv1.Ingress{TypeMeta: metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "Ingress"}, ObjectMeta: metav1.ObjectMeta{
		Name: "web", Namespace: namespace,
		Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"},
	}, Spec: netv1.IngressSpec{
		IngressClassName: &className,
		Rules: []netv1.IngressRule{{Host: host, IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
			Path: "/", PathType: &pathType, Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "web", Port: netv1.ServiceBackendPort{Number: 80}}},
		}}}}}},
		TLS: []netv1.IngressTLS{{Hosts: []string{host}, SecretName: "web-tls"}},
	}}
	deploymentJSON, err := json.Marshal(deployment)
	if err != nil {
		t.Fatal(err)
	}
	serviceJSON, err := json.Marshal(service)
	if err != nil {
		t.Fatal(err)
	}
	ingressJSON, err := json.Marshal(ingress)
	if err != nil {
		t.Fatal(err)
	}
	return []render.Object{
		{Kind: "Deployment", JSON: deploymentJSON}, {Kind: "Service", JSON: serviceJSON},
		{Kind: "Ingress", JSON: ingressJSON}, secret,
	}
}

func migrationLuncurObjects(t *testing.T, panelHTTPHost, panelTLSHost string, appTLSSecret render.Object) []render.Object {
	t.Helper()
	var tlsSecret corev1.Secret
	if err := json.Unmarshal(appTLSSecret.JSON, &tlsSecret); err != nil {
		t.Fatalf("decode panel TLS Secret: %v", err)
	}
	tlsSecret.Namespace = "luncur-system"
	secretJSON, err := json.Marshal(tlsSecret)
	if err != nil {
		t.Fatalf("encode panel TLS Secret: %v", err)
	}
	deployment := map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "luncur", "namespace": "luncur-system"},
		"spec": map[string]any{
			"replicas": 1,
			"strategy": map[string]any{"type": "Recreate"},
			"selector": map[string]any{"matchLabels": map[string]string{"app": "luncur"}},
			"template": map[string]any{"metadata": map[string]any{"labels": map[string]string{"app": "luncur"}}, "spec": map[string]any{
				"containers": []any{map[string]any{
					"name": "luncur", "image": "busybox:1.36",
					"command":        []string{"sh", "-c", "mkdir -p /www && printf ok > /www/index.html && httpd -f -p 8080 -h /www"},
					"args":           []string{"serve", "--gateway-provider", "traefik", "--cert-provider", "builtin"},
					"ports":          []any{map[string]any{"name": "http", "containerPort": 8080}},
					"readinessProbe": map[string]any{"httpGet": map[string]any{"path": "/", "port": int64(8080)}, "periodSeconds": int64(1)},
				}},
			}},
		},
	}
	service := corev1.Service{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}, ObjectMeta: metav1.ObjectMeta{Name: "luncur", Namespace: "luncur-system"}, Spec: corev1.ServiceSpec{
		Selector: map[string]string{"app": "luncur"}, Ports: []corev1.ServicePort{{Name: "http", Port: 80, TargetPort: intstr.FromInt32(8080)}},
	}}
	pathType := netv1.PathTypePrefix
	ingress := netv1.Ingress{TypeMeta: metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "Ingress"}, ObjectMeta: metav1.ObjectMeta{
		Name: "luncur", Namespace: "luncur-system", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"},
	}, Spec: netv1.IngressSpec{
		Rules: []netv1.IngressRule{
			{Host: panelHTTPHost, IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{Path: "/", PathType: &pathType, Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "luncur", Port: netv1.ServiceBackendPort{Number: 80}}}}}}}},
			{Host: panelTLSHost, IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{Path: "/", PathType: &pathType, Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{Name: "luncur", Port: netv1.ServiceBackendPort{Number: 80}}}}}}}},
		},
		TLS: []netv1.IngressTLS{{Hosts: []string{panelTLSHost}, SecretName: tlsSecret.Name}},
	}}
	deploymentJSON, err := json.Marshal(deployment)
	if err != nil {
		t.Fatalf("encode Luncur panel Deployment: %v", err)
	}
	serviceJSON, err := json.Marshal(service)
	if err != nil {
		t.Fatalf("encode Luncur panel Service: %v", err)
	}
	ingressJSON, err := json.Marshal(ingress)
	if err != nil {
		t.Fatalf("encode Luncur panel Ingress: %v", err)
	}
	return []render.Object{
		{Kind: "Secret", JSON: secretJSON},
		{Kind: "Deployment", JSON: deploymentJSON},
		{Kind: "Service", JSON: serviceJSON},
		{Kind: "Ingress", JSON: ingressJSON},
	}
}

// Keep the default host ports for local disposable clusters, while allowing
// CI to map the same ServiceLB ports onto non-privileged host ports.
func migrationProbePort(t *testing.T, env, fallback string) string {
	t.Helper()
	port := os.Getenv(env)
	if port == "" {
		port = fallback
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		t.Fatalf("invalid %s: expected TCP port 1–65535", env)
	}
	return port
}

func TestMigrationHostProbeMappedPorts(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" || r.URL.Path != "/health" {
			http.Error(w, "unexpected host or path", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()
	httpsServer := httptest.NewTLSServer(handler)
	defer httpsServer.Close()
	_, httpPort, err := net.SplitHostPort(httpServer.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, httpsPort, err := net.SplitHostPort(httpsServer.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(httpsServer.Certificate())
	probe := migrationHostProbe(roots, httpPort, httpsPort)
	for _, secure := range []bool{false, true} {
		target := gatewaymigration.ProbeTarget{Host: "example.com", Path: "/health", HTTPS: secure}
		status, err := probe(context.Background(), "127.0.0.1", target)
		if err != nil || status != http.StatusNoContent {
			t.Fatalf("mapped port probe HTTPS=%v: status=%d err=%v", secure, status, err)
		}
	}
}

func migrationHostProbe(roots *x509.CertPool, httpPort, httpsPort string) gatewaymigration.ProbeFunc {
	return func(ctx context.Context, _ string, target gatewaymigration.ProbeTarget) (int, error) {
		port, scheme := httpPort, "http"
		var tlsConfig *tls.Config
		if target.HTTPS {
			port, scheme = httpsPort, "https"
			tlsConfig = &tls.Config{ServerName: target.Host, RootCAs: roots, MinVersion: tls.VersionTLS12}
		}
		transport := &http.Transport{Proxy: nil, TLSClientConfig: tlsConfig, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		}}
		defer transport.CloseIdleConnections()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+target.Host+target.Path, nil)
		if err != nil {
			return 0, err
		}
		request.Host = target.Host
		response, err := (&http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(request)
		if err != nil {
			return 0, err
		}
		_ = response.Body.Close()
		return response.StatusCode, nil
	}
}

type migrationChartInstaller struct {
	runner     up.Runner
	kubeconfig string
}

func (i migrationChartInstaller) Install(serviceType string) error {
	return up.InstallSeimbangGatewayWithServiceType(i.runner, up.SeimbangDefaultChart, i.kubeconfig, "127.0.0.1", up.SeimbangDefaultProxyImage, up.SeimbangDefaultControllerImage, serviceType)
}

func (i migrationChartInstaller) Uninstall() error {
	out, err := i.runner.Run("helm", "uninstall", "seimbang", "--namespace", "seimbang-system", "--wait", "--timeout", "5m", "--kubeconfig", i.kubeconfig)
	if err != nil && strings.Contains(strings.ToLower(string(out)), "release: not found") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("uninstall Seimbang: %v\n%s", err, out)
	}
	return nil
}

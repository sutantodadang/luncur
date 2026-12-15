package gatewaymigration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/render"
	netv1 "k8s.io/api/networking/v1"
)

type migrationRuntime struct {
	fakeInventoryReader
	events           []string
	providerFailures int
}

func (r *migrationRuntime) GatewayMigrationCreateNamespace(context.Context, string) error {
	r.events = append(r.events, "namespace")
	return nil
}
func (r *migrationRuntime) GatewayMigrationDeleteNamespace(context.Context, string) error {
	r.events = append(r.events, "delete-namespace")
	return nil
}
func (r *migrationRuntime) EnsureSeimbangSecretAccess(context.Context, string) error {
	r.events = append(r.events, "secret-access")
	return nil
}
func (r *migrationRuntime) Apply(_ context.Context, namespace string, objects []render.Object) error {
	r.events = append(r.events, "apply:"+namespace)
	return nil
}
func (r *migrationRuntime) DeleteGatewayObjects(_ context.Context, namespace, name string) error {
	r.events = append(r.events, "delete-routes:"+namespace+"/"+name)
	return nil
}
func (r *migrationRuntime) DeleteObject(context.Context, string, string, string) error { return nil }
func (r *migrationRuntime) GatewayMigrationSetTraefikServiceType(_ context.Context, serviceType string) error {
	r.events = append(r.events, "traefik:"+serviceType)
	return nil
}
func (r *migrationRuntime) GatewayMigrationRestoreTraefikHelmChartConfig(context.Context, json.RawMessage, bool) error {
	r.events = append(r.events, "restore-traefik-config")
	return nil
}
func (r *migrationRuntime) GatewayMigrationWaitTraefikServiceType(_ context.Context, serviceType string, _ time.Duration) error {
	r.events = append(r.events, "wait-traefik:"+serviceType)
	return nil
}
func (r *migrationRuntime) GatewayMigrationWaitServiceLB(_ context.Context, namespace, service string, _ bool, _ time.Duration) error {
	r.events = append(r.events, "wait-seimbang-lb:"+namespace+"/"+service)
	return nil
}
func (r *migrationRuntime) GatewayMigrationWaitGatewayClass(context.Context, string, time.Duration) error {
	r.events = append(r.events, "wait-gatewayclass")
	return nil
}
func (r *migrationRuntime) GatewayMigrationWaitGateway(context.Context, string, string, time.Duration) error {
	r.events = append(r.events, "wait-gateway")
	return nil
}
func (r *migrationRuntime) WaitHTTPRoute(context.Context, string, string, time.Duration) error {
	r.events = append(r.events, "wait-route")
	return nil
}
func (r *migrationRuntime) GatewayMigrationSetLuncurProvider(_ context.Context, provider string) error {
	r.events = append(r.events, "provider:"+provider)
	if provider == "seimbang" && r.providerFailures > 0 {
		r.providerFailures--
		return errors.New("injected provider update failure")
	}
	return nil
}
func (r *migrationRuntime) GatewayMigrationWaitDeployment(context.Context, string, string, time.Duration) error {
	r.events = append(r.events, "wait-deployment")
	return nil
}

type migrationInstaller struct{ events []string }

func (i *migrationInstaller) Install(serviceType string) error {
	i.events = append(i.events, "install:"+serviceType)
	return nil
}
func (i *migrationInstaller) Uninstall() error { i.events = append(i.events, "uninstall"); return nil }

func TestMigrateStagesThenAutomaticallyRollsBackOnProviderFailure(t *testing.T) {
	ingress := minimalIngress("app", "luncur")
	runtime := &migrationRuntime{fakeInventoryReader: fakeInventoryReader{
		provider: "traefik", installed: true, certProvider: "builtin", image: "luncur:v0.10.0",
		ingresses: []netv1.Ingress{ingress}, nodes: 1, serviceType: "LoadBalancer",
		address: "127.0.0.1", apiReady: true,
	}, providerFailures: 1}
	installer := &migrationInstaller{}
	probeCalls := 0
	service := &Service{Cluster: runtime, Installer: installer, Image: "luncur:v0.10.0", Probe: func(context.Context, string, ProbeTarget) (int, error) { probeCalls++; return http.StatusOK, nil }}
	stateDir := filepath.Join(t.TempDir(), "state")
	err := service.Migrate(context.Background(), stateDir)
	if err == nil || !strings.Contains(err.Error(), "automatic rollback completed") {
		t.Fatalf("migration error = %v; want confirmed automatic rollback", err)
	}
	snapshot, err := LoadSnapshot(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Phase != PhaseRolledBack {
		t.Fatalf("snapshot phase = %s", snapshot.Phase)
	}
	if len(snapshot.ProbeBaseline) != 1 || probeCalls < 2 {
		t.Fatalf("rollback baseline/probe calls = %d/%d; want saved baseline and post-rollback probe", len(snapshot.ProbeBaseline), probeCalls)
	}
	if !containsEvent(runtime.events, "traefik:ClusterIP") || !containsEvent(runtime.events, "restore-traefik-config") || !containsEvent(runtime.events, "provider:traefik") {
		t.Fatalf("rollback sequence missing recovery steps: %v", runtime.events)
	}
	if len(installer.events) == 0 || installer.events[len(installer.events)-1] != "uninstall" {
		t.Fatalf("rollback did not remove staged release: %v", installer.events)
	}
}

func TestMigrateAndManualRollbackCompleteWithSavedProbeBaseline(t *testing.T) {
	runtime := &migrationRuntime{fakeInventoryReader: fakeInventoryReader{
		provider: "traefik", installed: true, certProvider: "builtin", image: "luncur:v0.10.0",
		ingresses: []netv1.Ingress{minimalIngress("app", "luncur")}, nodes: 1,
		serviceType: "LoadBalancer", address: "127.0.0.1", apiReady: true,
	}}
	installer := &migrationInstaller{}
	service := &Service{Cluster: runtime, Installer: installer, Image: "luncur:v0.10.0", Probe: func(context.Context, string, ProbeTarget) (int, error) { return http.StatusOK, nil }}
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := service.Migrate(context.Background(), stateDir); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !containsEvent(runtime.events, "wait-seimbang-lb:kube-system/seimbang-seimbang") {
		t.Fatalf("ServiceLB readiness must target K3s pod namespace and chart Service name: %v", runtime.events)
	}
	snapshot, err := LoadSnapshot(stateDir)
	if err != nil || snapshot.Phase != PhaseCommitted || len(snapshot.ProbeBaseline) != 1 {
		t.Fatalf("committed snapshot=%+v err=%v", snapshot, err)
	}
	if err := service.Rollback(context.Background(), stateDir); err != nil {
		t.Fatalf("manual rollback: %v", err)
	}
	snapshot, err = LoadSnapshot(stateDir)
	if err != nil || snapshot.Phase != PhaseRolledBack {
		t.Fatalf("rollback snapshot=%+v err=%v", snapshot, err)
	}
}

func TestMigrateRefusesExistingSnapshotBeforeClusterChanges(t *testing.T) {
	ingress := minimalIngress("app", "luncur")
	runtime := &migrationRuntime{fakeInventoryReader: fakeInventoryReader{
		provider: "traefik", installed: true, certProvider: "builtin", image: "luncur:v0.10.0",
		ingresses: []netv1.Ingress{ingress}, nodes: 1, serviceType: "LoadBalancer", address: "127.0.0.1", apiReady: true,
	}}
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, snapshotFileName), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := &Service{Cluster: runtime, Installer: &migrationInstaller{}, Image: "luncur:v0.10.0"}
	if err := service.Migrate(context.Background(), stateDir); err == nil || !strings.Contains(err.Error(), "snapshot already exists") {
		t.Fatalf("migration error = %v; want existing snapshot refusal", err)
	}
	if len(runtime.events) != 0 {
		t.Fatalf("cluster changed before snapshot refusal: %v", runtime.events)
	}
}

func TestProbeHTTPPinsAddressAndKeepsHostHeader(t *testing.T) {
	var host string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { host = r.Host; w.WriteHeader(http.StatusNoContent) }))
	defer server.Close()
	address := strings.TrimPrefix(server.URL, "http://")
	hostAddress, port, _ := strings.Cut(address, ":")
	status, err := probeHTTPPort(context.Background(), hostAddress, port, ProbeTarget{Host: "app.example.test", Path: "/health"})
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusNoContent || host != "app.example.test" {
		t.Fatalf("probe status/Host = %d/%q", status, host)
	}
}

func containsEvent(events []string, want string) bool {
	for _, event := range events {
		if event == want {
			return true
		}
	}
	return false
}

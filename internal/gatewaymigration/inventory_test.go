package gatewaymigration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	netv1 "k8s.io/api/networking/v1"
)

type fakeInventoryReader struct {
	provider                string
	installed               bool
	certProvider            string
	image                   string
	ingresses               []netv1.Ingress
	resources               []ResourceRef
	nodes                   int
	serviceType             string
	address                 string
	apiReady                bool
	helmConfig              json.RawMessage
	helmConfigExists        bool
	seimbangNamespaceExists bool
	conflicts               []ResourceRef
	err                     error
}

func (f fakeInventoryReader) DeploymentGatewayProvider(context.Context) (string, bool, error) {
	return f.provider, f.installed, f.err
}
func (f fakeInventoryReader) DeploymentCertProvider(context.Context) (string, bool, error) {
	return f.certProvider, f.installed, f.err
}
func (f fakeInventoryReader) GatewayMigrationDeploymentInfo(context.Context) (string, []string, error) {
	return f.image, []string{"serve", "--gateway-provider", f.provider}, f.err
}
func (f fakeInventoryReader) GatewayMigrationIngresses(context.Context) ([]netv1.Ingress, error) {
	return f.ingresses, f.err
}
func (f fakeInventoryReader) GatewayMigrationTraefikResources(_ context.Context, visit func(string, string, string)) error {
	for _, resource := range f.resources {
		visit(resource.Kind, resource.Namespace, resource.Name)
	}
	return f.err
}
func (f fakeInventoryReader) GatewayMigrationNodeCount(context.Context) (int, error) {
	return f.nodes, f.err
}
func (f fakeInventoryReader) GatewayMigrationTraefikService(context.Context) (string, string, error) {
	return f.serviceType, f.address, f.err
}
func (f fakeInventoryReader) GatewayMigrationTraefikHelmChartConfig(context.Context) (json.RawMessage, bool, error) {
	return f.helmConfig, f.helmConfigExists, f.err
}
func (f fakeInventoryReader) GatewayMigrationGatewayAPIReady(context.Context) (bool, error) {
	return f.apiReady, f.err
}
func (f fakeInventoryReader) GatewayMigrationSeimbangNamespaceExists(context.Context) (bool, error) {
	return f.seimbangNamespaceExists, f.err
}
func (f fakeInventoryReader) GatewayMigrationResourceConflicts(_ context.Context, _ []netv1.Ingress, visit func(kind, namespace, name string)) error {
	for _, conflict := range f.conflicts {
		visit(conflict.Kind, conflict.Namespace, conflict.Name)
	}
	return f.err
}

func TestReadInventoryCollectsProviderAndKubeState(t *testing.T) {
	wantIngress := minimalIngress("web", "luncur")
	reader := fakeInventoryReader{
		provider: "traefik", installed: true, certProvider: "builtin",
		image:     "ghcr.io/sutantodadang/luncur:v0.10.0",
		ingresses: []netv1.Ingress{wantIngress},
		resources: []ResourceRef{{Kind: "Middleware", Namespace: "luncur-web", Name: "auth"}},
		nodes:     1, serviceType: "LoadBalancer", address: "46.250.231.108", apiReady: true,
	}
	got, err := ReadInventory(context.Background(), reader, "ghcr.io/sutantodadang/luncur:v0.10.0")
	if err != nil {
		t.Fatal(err)
	}
	if got.GatewayProvider != "traefik" || got.CertProvider != "builtin" || got.LuncurImage != "ghcr.io/sutantodadang/luncur:v0.10.0" || got.NodeCount != 1 || got.PublicAddress != "46.250.231.108" {
		t.Fatalf("inventory scalar fields = %+v", got)
	}
	if len(got.Ingresses) != 1 || got.Ingresses[0].Name != "web" || len(got.TraefikResources) != 1 {
		t.Fatalf("inventory resources = %+v", got)
	}
}

func TestReadInventoryRequiresInstalledLuncurAndPropagatesErrors(t *testing.T) {
	if _, err := ReadInventory(context.Background(), fakeInventoryReader{}, ""); err == nil {
		t.Fatal("expected missing Luncur Deployment error")
	}
	wantErr := errors.New("kube unavailable")
	if _, err := ReadInventory(context.Background(), fakeInventoryReader{err: wantErr}, ""); !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want wrapped %v", err, wantErr)
	}
}

func TestReadInventoryMarksValuesSecretsWithoutReadingTheirData(t *testing.T) {
	reader := fakeInventoryReader{
		provider: "traefik", installed: true, certProvider: "builtin", image: "luncur:v0.10.0",
		nodes: 1, serviceType: "LoadBalancer", address: "46.250.231.108", apiReady: true,
		helmConfigExists: true,
		helmConfig:       json.RawMessage(`{"apiVersion":"helm.cattle.io/v1","kind":"HelmChartConfig","metadata":{"name":"traefik","namespace":"kube-system"},"spec":{"valuesSecrets":[{"name":"private-values","keys":["dns-token"]}]}}`),
	}
	got, err := ReadInventory(context.Background(), reader, "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.TraefikConfigUsesValuesSecrets {
		t.Fatal("expected valuesSecrets to be reported as requiring manual review")
	}
	if strings.Contains(string(got.TraefikHelmConfig), "secret-value") {
		t.Fatalf("inventory unexpectedly contains Secret data: %s", got.TraefikHelmConfig)
	}
}

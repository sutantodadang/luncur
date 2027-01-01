package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/gatewaymigration"
)

type migrationHelmRunner struct {
	output []byte
	err    error
	called bool
}

func (r *migrationHelmRunner) Run(name string, args ...string) ([]byte, error) {
	r.called = true
	if name != "helm" || strings.Join(args, " ") != "version --short" {
		return nil, errors.New("unexpected command")
	}
	return r.output, r.err
}

func TestGatewayMigrateCommandDefaultsToDryRun(t *testing.T) {
	cmd := gatewayMigrateCmd()
	if cmd.Flags().Lookup("execute") == nil || cmd.Flags().Lookup("approve-downtime") == nil || cmd.Flags().Lookup("kubeconfig") == nil {
		t.Fatal("gateway migrate command missing safety or kubeconfig flags")
	}
	if err := validateGatewayMigrationOptions(false, false); err != nil {
		t.Fatalf("default dry-run rejected: %v", err)
	}
}

func TestGatewayMigrateRequiresDowntimeAcknowledgement(t *testing.T) {
	if err := validateGatewayMigrationOptions(true, false); err == nil || !strings.Contains(err.Error(), "--approve-downtime") {
		t.Fatalf("execute without downtime approval error = %v", err)
	}
	if err := validateGatewayMigrationOptions(false, true); err == nil {
		t.Fatal("downtime approval without execute should fail")
	}
	if err := validateGatewayMigrationOptions(true, true); err != nil {
		t.Fatalf("approved execution rejected: %v", err)
	}
}

func TestGatewayMigrationHelmCheck(t *testing.T) {
	missing := &migrationHelmRunner{output: []byte("helm not found"), err: errors.New("not found")}
	err := requireGatewayMigrationHelm(missing)
	if err == nil || !strings.Contains(err.Error(), "helm is required") || !missing.called {
		t.Fatalf("missing Helm error = %v, called=%v", err, missing.called)
	}

	available := &migrationHelmRunner{}
	if err := requireGatewayMigrationHelm(available); err != nil {
		t.Fatalf("available Helm rejected: %v", err)
	}
}

func TestPrintGatewayMigrationPlanDoesNotPrintSecretValues(t *testing.T) {
	cmd := gatewayMigrateCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	inventory := gatewaymigration.Inventory{
		LuncurImage: "ghcr.io/example/luncur:v0.10.0", GatewayProvider: "traefik",
		CertProvider: "builtin", NodeCount: 1, PublicAddress: "46.250.231.108", TraefikServiceType: "LoadBalancer",
	}
	plan := gatewaymigration.Plan{Hosts: []string{"web.example.test"}, TLSSecrets: []string{"luncur-web/web-tls"}, Ingresses: []gatewaymigration.IngressPlan{{}}, RouteCount: 1}
	printGatewayMigrationPlan(cmd, inventory, plan)
	got := out.String()
	if strings.Contains(got, "secret-value") || !strings.Contains(got, "web.example.test") || !strings.Contains(got, "TLS Secrets: 1") {
		t.Fatalf("plan output leaked or omitted summary: %s", got)
	}
}

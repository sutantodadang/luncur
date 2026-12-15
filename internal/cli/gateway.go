package cli

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/gatewaymigration"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/up"
)

func gatewayCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "gateway", Short: "Inspect and migrate the ingress gateway"}
	cmd.AddCommand(gatewayMigrateCmd())
	cmd.AddCommand(gatewayRollbackCmd())
	return cmd
}

func gatewayMigrateCmd() *cobra.Command {
	var execute, approveDowntime bool
	var kubeconfig, stateDir string
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Preflight or migrate Traefik to Seimbang",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateGatewayMigrationOptions(execute, approveDowntime); err != nil {
				return err
			}
			if runtime.GOOS != "linux" {
				return fmt.Errorf("gateway migration must run on the Luncur K3s VPS")
			}
			kc, err := kube.New(kubeconfig)
			if err != nil {
				return err
			}
			inventory, err := gatewaymigration.ReadInventory(cmd.Context(), kc, defaultImage())
			if err != nil {
				return err
			}
			plan := gatewaymigration.BuildPlan(inventory)
			printGatewayMigrationPlan(cmd, inventory, plan)
			if len(plan.Blockers) != 0 {
				return fmt.Errorf("migration preflight found %d blocker(s); no changes made", len(plan.Blockers))
			}
			if !execute {
				cmd.Println("Preflight passed. Dry run only; no cluster changes made.")
				return nil
			}
			if err := requireGatewayMigrationHelm(up.ExecRunner{}); err != nil {
				return err
			}
			service := newGatewayMigrationService(kc, up.ExecRunner{}, kubeconfig, inventory.PublicAddress)
			migrationCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := service.Migrate(migrationCtx, stateDir); err != nil {
				return err
			}
			cmd.Printf("Migration complete. Rollback snapshot: %s/snapshot.json\n", stateDir)
			return nil
		},
	}
	cmd.Flags().BoolVar(&execute, "execute", false, "execute migration after successful preflight")
	cmd.Flags().BoolVar(&approveDowntime, "approve-downtime", false, "acknowledge public HTTP/HTTPS outage during same-IP cutover")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", up.K3sKubeconfig, "K3s kubeconfig path")
	cmd.Flags().StringVar(&stateDir, "state-dir", defaultGatewayMigrationStateDir, "private rollback snapshot directory")
	return cmd
}

const defaultGatewayMigrationStateDir = "/var/lib/luncur/gateway-migration"

func requireGatewayMigrationHelm(runner up.Runner) error {
	out, err := runner.Run("helm", "version", "--short")
	if err != nil {
		return fmt.Errorf("helm is required for gateway migration: %v\n%s", err, out)
	}
	return nil
}

func gatewayRollbackCmd() *cobra.Command {
	var kubeconfig, stateDir string
	cmd := &cobra.Command{
		Use:   "rollback",
		Short: "Restore Traefik from a gateway migration snapshot",
		RunE: func(cmd *cobra.Command, args []string) error {
			if runtime.GOOS != "linux" {
				return fmt.Errorf("gateway rollback must run on the Luncur K3s VPS")
			}
			kc, err := kube.New(kubeconfig)
			if err != nil {
				return err
			}
			snapshot, err := gatewaymigration.LoadSnapshot(stateDir)
			if err != nil {
				return err
			}
			service := newGatewayMigrationService(kc, up.ExecRunner{}, kubeconfig, snapshot.PublicAddress)
			if err := service.Rollback(cmd.Context(), stateDir); err != nil {
				return err
			}
			cmd.Println("Traefik restored. Original Ingress resources retained.")
			return nil
		},
	}
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", up.K3sKubeconfig, "K3s kubeconfig path")
	cmd.Flags().StringVar(&stateDir, "state-dir", defaultGatewayMigrationStateDir, "migration snapshot directory")
	return cmd
}

type gatewayMigrationInstaller struct {
	runner              up.Runner
	kubeconfig, address string
}

func (i gatewayMigrationInstaller) Install(serviceType string) error {
	return up.InstallSeimbangGatewayWithServiceType(i.runner, up.SeimbangDefaultChart, i.kubeconfig, i.address,
		up.SeimbangDefaultProxyImage, up.SeimbangDefaultControllerImage, serviceType)
}

func (i gatewayMigrationInstaller) Uninstall() error {
	out, err := i.runner.Run("helm", "uninstall", "seimbang", "--namespace", "seimbang-system", "--wait", "--timeout", "5m", "--kubeconfig", i.kubeconfig)
	if err != nil && strings.Contains(strings.ToLower(string(out)), "release: not found") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("uninstall Seimbang chart: %v\n%s", err, out)
	}
	return nil
}

func newGatewayMigrationService(kc *kube.Client, runner up.Runner, kubeconfig, address string) *gatewaymigration.Service {
	return &gatewaymigration.Service{
		Cluster:   kc,
		Installer: gatewayMigrationInstaller{runner: runner, kubeconfig: kubeconfig, address: address},
		Image:     defaultImage(),
	}
}

func validateGatewayMigrationOptions(execute, approveDowntime bool) error {
	if approveDowntime && !execute {
		return fmt.Errorf("--approve-downtime requires --execute")
	}
	if execute && !approveDowntime {
		return fmt.Errorf("--execute requires --approve-downtime for same-IP cutover")
	}
	return nil
}

func printGatewayMigrationPlan(cmd *cobra.Command, inventory gatewaymigration.Inventory, plan gatewaymigration.Plan) {
	cmd.Printf("Luncur image: %s\n", inventory.LuncurImage)
	cmd.Printf("Gateway/cert provider: %s/%s\n", inventory.GatewayProvider, inventory.CertProvider)
	cmd.Printf("K3s nodes: %d\n", inventory.NodeCount)
	cmd.Printf("Traefik Service: %s at %s\n", inventory.TraefikServiceType, inventory.PublicAddress)
	cmd.Printf("Ingresses: %d; HTTPRoutes to stage: %d; public hosts: %d; TLS Secrets: %d\n",
		len(plan.Ingresses), plan.RouteCount, len(plan.Hosts), len(plan.TLSSecrets))
	if len(plan.Hosts) != 0 {
		cmd.Printf("Hosts: %s\n", strings.Join(plan.Hosts, ", "))
	}
	if len(plan.Blockers) != 0 {
		cmd.Println("Blockers:")
		for _, blocker := range plan.Blockers {
			cmd.Printf("- %s\n", blocker)
		}
	}
}

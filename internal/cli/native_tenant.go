package cli

import (
	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/nativetenant"
)

func nativeTenantCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "native-tenant", Short: "Render isolated native application tenant manifests"}
	config := nativetenant.DefaultConfig()
	render := &cobra.Command{
		Use:   "render NAMESPACE",
		Short: "Print tenant policy, team RBAC and HA operator YAML (does not apply anything)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			config.Namespace = args[0]
			data, err := nativetenant.Render(config)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	flags := render.Flags()
	flags.StringVar(&config.Image, "operator-image", "", "Explicit trusted Luncur image containing the native operator (required)")
	flags.StringVar(&config.OperatorNamespace, "operator-namespace", config.OperatorNamespace, "Existing trusted operator namespace")
	flags.StringVar(&config.ViewerGroup, "viewer-group", "", "Kubernetes/OIDC read-only group (optional)")
	flags.StringVar(&config.WriterGroup, "writer-group", "", "Trusted workload operator group (optional)")
	flags.Int32Var(&config.GPUQuota, "gpu-quota", config.GPUQuota, "Maximum NVIDIA GPU requests for the tenant (default denies GPU)")
	flags.StringVar(&config.DNSNamespace, "dns-namespace", config.DNSNamespace, "Cluster DNS pod namespace")
	flags.StringVar(&config.DNSLabelKey, "dns-label-key", config.DNSLabelKey, "Cluster DNS pod label key")
	flags.StringVar(&config.DNSLabelValue, "dns-label-value", config.DNSLabelValue, "Cluster DNS pod label value")
	cmd.AddCommand(render)
	return cmd
}

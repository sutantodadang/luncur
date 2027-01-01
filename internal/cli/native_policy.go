package cli

import (
	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/nativepolicy"
)

func nativePolicyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "native-policy", Short: "Render opt-in native production release admission and RBAC"}
	var config nativepolicy.Config
	render := &cobra.Command{
		Use: "render NAMESPACE", Short: "Print Kubernetes admission policies and release roles (does not apply anything)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			config.Namespace = args[0]
			data, err := nativepolicy.Render(config)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	render.Flags().StringVar(&config.PublisherGroup, "publisher-group", "", "Kubernetes group authorized to publish immutable Releases")
	render.Flags().StringVar(&config.ApproverGroup, "approver-group", "", "Distinct Kubernetes group authorized to deploy/roll back")
	render.Flags().StringArrayVar(&config.RegistryPrefixes, "registry-prefix", nil, "Approved registry/repository prefix ending in / (repeatable)")
	cmd.AddCommand(render)
	return cmd
}

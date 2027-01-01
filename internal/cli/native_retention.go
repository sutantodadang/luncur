package cli

import (
	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/nativeretention"
)

func nativeRetentionCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "native-retention", Short: "Render optional metadata audit and external OTLP log retention config"}
	audit := &cobra.Command{
		Use: "audit NAMESPACE", Short: "Print an API server audit policy file (not a Kubernetes resource)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := nativeretention.AuditPolicy(args[0])
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	var c nativeretention.CollectorConfig
	logs := &cobra.Command{
		Use: "collector", Short: "Print OTLP HTTP configuration for an existing trusted OTel Collector Contrib", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := nativeretention.Collector(c)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	logs.Flags().StringVarP(&c.Namespace, "namespace", "n", "", "Workload namespace (exclusive with --audit)")
	logs.Flags().BoolVar(&c.Audit, "audit", false, "Collect dedicated administrator audit log file instead of application logs")
	logs.Flags().StringVar(&c.Endpoint, "endpoint", "", "Trusted external HTTPS OTLP HTTP base endpoint")
	cmd.AddCommand(audit, logs)
	return cmd
}

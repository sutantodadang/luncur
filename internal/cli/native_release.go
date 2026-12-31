package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/native"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

// The native release CLI uses the caller's kubeconfig/RBAC, not the legacy
// Luncur server or its token/database.
func nativeReleaseCmd() *cobra.Command {
	var namespace, kubeconfig, kubeContext, cluster string
	cmd := &cobra.Command{
		Use:   "native-release",
		Short: "Manage immutable releases for the experimental native operator",
	}
	cmd.PersistentFlags().StringVarP(&namespace, "namespace", "n", "", "Application/Release namespace (required)")
	cmd.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path (defaults to standard kubeconfig loading rules)")
	cmd.PersistentFlags().StringVar(&kubeContext, "context", "", "Kubernetes context (defaults to current context)")
	connect := func() (dynamic.Interface, error) {
		if len(validation.IsDNS1123Label(namespace)) != 0 {
			return nil, fmt.Errorf("valid --namespace is required")
		}
		loading := clientcmd.NewDefaultClientConfigLoadingRules()
		loading.ExplicitPath = kubeconfig
		cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
		if err != nil {
			return nil, fmt.Errorf("kube config: %w", err)
		}
		return dynamic.NewForConfig(cfg)
	}
	promote := &cobra.Command{
		Use:   "promote APPLICATION RELEASE",
		Short: "Select a Release for an Application (or select an older Release to roll back its image)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connect()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()
			ref, err := native.PromoteRelease(ctx, client, namespace, args[0], args[1])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Application %s/%s now selects Release %s (UID %s); watch Application status for rollout result\n", namespace, args[0], ref.Name, ref.UID)
			return err
		},
	}
	export := &cobra.Command{
		Use:   "export RELEASE",
		Short: "Write a bounded JSON release record to stdout for external archival",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(validation.IsDNS1123Label(cluster)) != 0 {
				return fmt.Errorf("valid --cluster-id is required")
			}
			client, err := connect()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()
			record, err := native.ExportRelease(ctx, client, cluster, namespace, args[0])
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetIndent("", "  ")
			return encoder.Encode(record)
		},
	}
	export.Flags().StringVar(&cluster, "cluster-id", "", "Unique cluster identifier included in archive records (required)")
	var maxRecords int
	exportAll := &cobra.Command{
		Use:   "export-all",
		Short: "Stream a bounded namespace Release archive in NDJSON; discard output on error",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(validation.IsDNS1123Label(cluster)) != 0 {
				return fmt.Errorf("valid --cluster-id is required")
			}
			if maxRecords < 1 || maxRecords > 10000 {
				return fmt.Errorf("--max-records must be between 1 and 10000")
			}
			client, err := connect()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()
			return native.ExportReleases(ctx, client, cluster, namespace, maxRecords, cmd.OutOrStdout())
		},
	}
	exportAll.Flags().StringVar(&cluster, "cluster-id", "", "Unique cluster identifier included in archive records (required)")
	exportAll.Flags().IntVar(&maxRecords, "max-records", 200, "Maximum number of records; fail if exceeded")
	cmd.AddCommand(promote, export, exportAll)
	return cmd
}

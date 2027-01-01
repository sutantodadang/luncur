package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/native"
	"k8s.io/apimachinery/pkg/types"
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
	var artifactUID, artifactURI, artifactFile string
	var artifactLimit int64
	verifyArtifact := &cobra.Command{
		Use: "verify-artifact RELEASE", Short: "Compare independently retrieved local bytes with an immutable Release artifact checksum",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if kubeContext == "" || artifactUID == "" || artifactURI == "" || artifactFile == "" ||
				artifactLimit < 1 || artifactLimit > native.MaxArtifactVerificationBytes {
				return fmt.Errorf("explicit --context, --release-uid, --uri, --file and valid --max-bytes required")
			}
			// Do not open a FIFO, device or symlink. Only a reviewed regular
			// file that an authorized external storage client retrieved.
			info, err := os.Lstat(artifactFile)
			if err != nil || !info.Mode().IsRegular() || info.Size() > artifactLimit {
				return fmt.Errorf("existing regular artifact file within --max-bytes required")
			}
			f, err := os.Open(artifactFile)
			if err != nil {
				return fmt.Errorf("open artifact file: %w", err)
			}
			defer f.Close()
			opened, err := f.Stat()
			if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() > artifactLimit {
				return fmt.Errorf("artifact file identity or size changed")
			}
			client, err := connect()
			if err != nil {
				return err
			}
			expected := native.ReleaseRef{Name: args[0], UID: types.UID(artifactUID)}
			result, err := native.VerifyReleaseArtifact(cmd.Context(), client, namespace, expected, artifactURI, f, artifactLimit)
			if err != nil {
				return err
			}
			after, err := f.Stat()
			if err != nil || after.Size() != opened.Size() || result.Bytes != opened.Size() || !after.ModTime().Equal(opened.ModTime()) {
				return fmt.Errorf("artifact file changed during verification")
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(result)
		},
	}
	verifyArtifact.Flags().StringVar(&artifactUID, "release-uid", "", "Reviewed live immutable Release UID")
	verifyArtifact.Flags().StringVar(&artifactURI, "uri", "", "Exact credential-free artifact URI from Release")
	verifyArtifact.Flags().StringVar(&artifactFile, "file", "", "Regular file retrieved independently using authorized storage client")
	verifyArtifact.Flags().Int64Var(&artifactLimit, "max-bytes", 1<<30, "Maximum bytes to verify (default 1 GiB, up to 1 TiB)")
	cmd.AddCommand(promote, export, exportAll, verifyArtifact)
	return cmd
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/native"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

const maxApplicationBackupBytes = 1 << 20

func readApplicationBackup(path string) (native.ApplicationBackup, error) {
	var b native.ApplicationBackup
	f, err := os.Open(path)
	if err != nil {
		return b, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxApplicationBackupBytes {
		return b, fmt.Errorf("existing regular backup file at most 1 MiB required")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxApplicationBackupBytes+1))
	if err != nil || len(data) > maxApplicationBackupBytes {
		return b, fmt.Errorf("could not read bounded backup file")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&b); err != nil {
		return native.ApplicationBackup{}, fmt.Errorf("invalid application backup: %w", err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return native.ApplicationBackup{}, fmt.Errorf("backup file must contain one JSON record")
	}
	return b, nil
}

func nativeBackupCmd() *cobra.Command {
	var namespace, kubeContext, kubeconfig, clusterID string
	root := &cobra.Command{
		Use: "native-backup", Short: "Export or stage recovery of digest-pinned native Application metadata",
	}
	root.PersistentFlags().StringVarP(&namespace, "namespace", "n", "", "Explicit Kubernetes namespace")
	root.PersistentFlags().StringVar(&kubeContext, "context", "", "Explicit Kubernetes context")
	root.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path")
	connect := func() (dynamic.Interface, error) {
		if kubeContext == "" || len(validation.IsDNS1123Label(namespace)) != 0 {
			return nil, fmt.Errorf("explicit --context and --namespace required")
		}
		loading := clientcmd.NewDefaultClientConfigLoadingRules()
		loading.ExplicitPath = kubeconfig
		cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
		if err != nil {
			return nil, err
		}
		return dynamic.NewForConfig(cfg)
	}
	export := &cobra.Command{
		Use: "export APPLICATION", Short: "Write desired Application and immutable Release metadata (no data or secrets)",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connect()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()
			backup, err := native.ExportApplicationBackup(ctx, client, clusterID, namespace, args[0])
			if err != nil {
				return err
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(backup)
		},
	}
	export.Flags().StringVar(&clusterID, "cluster-id", "", "Unique source cluster ID required for archive records")
	restoreCmd := func(stage bool) *cobra.Command {
		var path, sourceUID, releaseName, releaseUID string
		var apply bool
		use, short := "restore-release TARGET_NAME", "Dry-run creation of one independently reviewed immutable Release"
		if stage {
			use, short = "stage-application TARGET_NAME", "Dry-run staging an Application without Pods, schedules or traffic"
		}
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				if path == "" || sourceUID == "" || (stage && (releaseName == "" || releaseUID == "")) {
					return fmt.Errorf("backup file and reviewed source UID required; staging also requires target Release name and UID")
				}
				b, err := readApplicationBackup(path)
				if err != nil {
					return err
				}
				client, err := connect()
				if err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
				defer cancel()
				o := native.BackupRestoreOptions{Namespace: namespace, Name: args[0], SourceUID: types.UID(sourceUID),
					Release: native.ReleaseRef{Name: releaseName, UID: types.UID(releaseUID)}, Apply: apply}
				var result native.BackupRestoreResult
				if stage {
					result, err = native.StageBackupApplication(ctx, client, b, o)
				} else {
					result, err = native.RestoreBackupRelease(ctx, client, b, o)
				}
				if err != nil {
					return err
				}
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			},
		}
		cmd.Flags().StringVar(&path, "archive", "", "Verified local Application backup JSON")
		cmd.Flags().StringVar(&sourceUID, "source-uid", "", "Exact reviewed original Application UID")
		cmd.Flags().BoolVar(&apply, "apply", false, "Create only; default is server-side dry-run")
		if stage {
			cmd.Flags().StringVar(&releaseName, "release", "", "Independently restored target Release name")
			cmd.Flags().StringVar(&releaseUID, "release-uid", "", "Reviewed target Release UID")
		}
		return cmd
	}
	root.AddCommand(export, restoreCmd(false), restoreCmd(true))
	return root
}

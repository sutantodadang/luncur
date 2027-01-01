package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/native"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

func nativeVolumeCmd() *cobra.Command {
	var namespace, kubeContext, kubeconfig string
	root := &cobra.Command{Use: "native-volume", Short: "Request CSI snapshots and restore new PVCs (opt-in)"}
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
	run := func(cmd *cobra.Command, action func(context.Context, dynamic.Interface) (native.VolumeRecoveryResult, error)) error {
		client, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
		defer cancel()
		result, err := action(ctx, client)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(result)
	}
	var snapshotOptions native.SnapshotVolumeOptions
	var claimUID string
	snapshot := &cobra.Command{
		Use: "snapshot CLAIM", Short: "Dry-run a retained CSI snapshot after application quiescence",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if claimUID == "" || snapshotOptions.Name == "" || snapshotOptions.SnapshotClass == "" || !snapshotOptions.ConfirmQuiesced {
				return fmt.Errorf("--claim-uid, --name, --snapshot-class and --confirm-quiesced required")
			}
			o := snapshotOptions
			o.Namespace, o.Claim, o.ClaimUID = namespace, args[0], types.UID(claimUID)
			return run(cmd, func(ctx context.Context, client dynamic.Interface) (native.VolumeRecoveryResult, error) {
				return native.CreateVolumeSnapshot(ctx, client, o)
			})
		},
	}
	snapshot.Flags().StringVar(&snapshotOptions.Name, "name", "", "New unique VolumeSnapshot name")
	snapshot.Flags().StringVar(&claimUID, "claim-uid", "", "Reviewed source PVC UID")
	snapshot.Flags().StringVar(&snapshotOptions.SnapshotClass, "snapshot-class", "", "Existing compatible Retain VolumeSnapshotClass")
	snapshot.Flags().BoolVar(&snapshotOptions.ConfirmQuiesced, "confirm-quiesced", false, "Confirm independent application-consistent quiescence through snapshot completion")
	snapshot.Flags().BoolVar(&snapshotOptions.Apply, "apply", false, "Create only; default is server-side dry-run")
	var restoreOptions native.RestoreVolumeOptions
	var snapshotUID string
	restore := &cobra.Command{
		Use: "restore SNAPSHOT", Short: "Dry-run a new filesystem PVC from a ready snapshot in the same namespace",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if snapshotUID == "" || restoreOptions.Name == "" || restoreOptions.StorageClass == "" || restoreOptions.Size == "" || restoreOptions.AccessMode == "" {
				return fmt.Errorf("--snapshot-uid, --name, --storage-class, --size and --access-mode required")
			}
			o := restoreOptions
			o.Namespace, o.Snapshot, o.SnapshotUID = namespace, args[0], types.UID(snapshotUID)
			return run(cmd, func(ctx context.Context, client dynamic.Interface) (native.VolumeRecoveryResult, error) {
				return native.RestoreVolumeSnapshot(ctx, client, o)
			})
		},
	}
	restore.Flags().StringVar(&restoreOptions.Name, "name", "", "New unique PVC name")
	restore.Flags().StringVar(&snapshotUID, "snapshot-uid", "", "Reviewed ready VolumeSnapshot UID")
	restore.Flags().StringVar(&restoreOptions.StorageClass, "storage-class", "", "Existing compatible CSI StorageClass")
	restore.Flags().StringVar(&restoreOptions.Size, "size", "", "Requested capacity (at least snapshot restoreSize, e.g. 10Gi)")
	restore.Flags().StringVar(&restoreOptions.AccessMode, "access-mode", "", "One explicit Kubernetes access mode supported by the driver")
	restore.Flags().BoolVar(&restoreOptions.Apply, "apply", false, "Create only; default is server-side dry-run")
	root.AddCommand(snapshot, restore)
	return root
}

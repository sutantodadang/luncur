package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/nativemigration"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

func migrateCmd() *cobra.Command {
	root := &cobra.Command{Use: "migrate", Short: "Plan explicit runtime migrations"}
	native := &cobra.Command{Use: "native", Short: "Stage a supported legacy workload in a separate native namespace"}
	var source, target, kubeconfig, kubeContext, image, planID, uid, planFile, workloadKind, releaseName string
	var activationDryRun, restoredVolumes, confirmVolumeRestore bool
	var dryRun bool
	native.PersistentFlags().StringVar(&source, "source-namespace", "", "Legacy workload namespace (plan/apply)")
	native.PersistentFlags().StringVarP(&target, "namespace", "n", "", "Existing restricted native namespace")
	native.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path (standard loading rules by default)")
	native.PersistentFlags().StringVar(&kubeContext, "context", "", "Kubernetes context (current context by default)")
	native.PersistentFlags().StringVar(&image, "image", "", "Independently verified digest-pinned source image (plan/apply)")
	native.PersistentFlags().StringVar(&releaseName, "release", "", "Independently published target Release matching the verified source digest (plan/apply)")
	native.PersistentFlags().StringVar(&workloadKind, "workload-kind", "", "Source workload kind (deployment or cron)")
	native.PersistentFlags().BoolVar(&restoredVolumes, "restored-volumes", false, "Plan/apply independently restored, same-name target PVCs")
	connect := func() (nativemigration.Service, error) {
		loading := clientcmd.NewDefaultClientConfigLoadingRules()
		loading.ExplicitPath = kubeconfig
		cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
		if err != nil {
			return nativemigration.Service{}, fmt.Errorf("kube config: %w", err)
		}
		cfg.Timeout = 15 * time.Second
		typed, err := kubernetes.NewForConfig(cfg)
		if err != nil {
			return nativemigration.Service{}, err
		}
		dyn, err := dynamic.NewForConfig(cfg)
		return nativemigration.Service{Kube: typed, Dynamic: dyn}, err
	}
	request := func(name string) nativemigration.Request {
		return nativemigration.Request{SourceNamespace: source, TargetNamespace: target, Name: name, Image: image, RestoredVolumes: restoredVolumes, WorkloadKind: workloadKind, ReleaseName: releaseName}
	}
	printJSON := func(cmd *cobra.Command, v any) error {
		e := json.NewEncoder(cmd.OutOrStdout())
		e.SetIndent("", "  ")
		return e.Encode(v)
	}
	plan := &cobra.Command{Use: "plan APPLICATION", Short: "Read-only migration inventory and reviewed plan fingerprint", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		s, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
		defer cancel()
		p, err := s.Plan(ctx, request(args[0]))
		if err != nil {
			return err
		}
		if err = printJSON(cmd, p); err != nil {
			return err
		}
		if len(p.Blockers) > 0 {
			return fmt.Errorf("migration blocked; inspect plan")
		}
		return nil
	}}
	apply := &cobra.Command{Use: "apply APPLICATION", Short: "Create a suspended private Application only; never switch traffic", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if planID == "" {
			return fmt.Errorf("--plan-id from reviewed plan required")
		}
		s, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
		defer cancel()
		result, err := s.Apply(ctx, request(args[0]), planID, dryRun)
		if err != nil {
			return err
		}
		return printJSON(cmd, result)
	}}
	apply.Flags().StringVar(&planID, "plan-id", "", "Exact reviewed migration plan ID (required)")
	apply.Flags().BoolVar(&dryRun, "dry-run", false, "Server-side dry-run; do not persist any object")
	status := &cobra.Command{Use: "status APPLICATION", Short: "Show migration identity and whether staging remains untouched", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		s, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
		defer cancel()
		result, err := s.Status(ctx, target, args[0])
		if err != nil {
			return err
		}
		return printJSON(cmd, result)
	}}
	rollback := &cobra.Command{Use: "rollback APPLICATION", Short: "Abandon only an untouched staging Application by explicit UID", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if uid == "" {
			return fmt.Errorf("--uid from migration status required")
		}
		s, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
		defer cancel()
		if err = s.Rollback(ctx, target, args[0], uid); err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "Staging Application deletion requested. Legacy workload and configuration were not modified.")
		return err
	}}
	rollback.Flags().StringVar(&uid, "uid", "", "Untouched staging Application UID (required)")
	activate := &cobra.Command{Use: "activate APPLICATION", Short: "Restore reviewed replicas/HPA or schedule after legacy quiescence; no traffic switch", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if planFile == "" || uid == "" || target == "" {
			return fmt.Errorf("--plan-file, --namespace and --uid are required")
		}
		f, err := os.Open(planFile)
		if err != nil {
			return err
		}
		defer f.Close()
		// Plans are bounded, contain no secret data, and must have been
		// reviewed before applying. Reject malformed or oversized files.
		raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		if err != nil {
			return err
		}
		if len(raw) > 1<<20 {
			return fmt.Errorf("migration plan exceeds 1 MiB")
		}
		var reviewed nativemigration.Plan
		if err = json.Unmarshal(raw, &reviewed); err != nil {
			return fmt.Errorf("invalid migration plan JSON")
		}
		if reviewed.Request.Name != args[0] || reviewed.Request.TargetNamespace != target {
			return fmt.Errorf("plan destination does not match explicit command")
		}
		s, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
		defer cancel()
		result, err := s.Activate(ctx, reviewed, uid, activationDryRun, confirmVolumeRestore)
		if err != nil {
			return err
		}
		return printJSON(cmd, result)
	}}
	activate.Flags().StringVar(&planFile, "plan-file", "", "Previously reviewed plan JSON")
	activate.Flags().StringVar(&uid, "uid", "", "Untouched staging Application UID")
	activate.Flags().BoolVar(&activationDryRun, "dry-run", false, "Server-side dry-run; do not activate")
	activate.Flags().BoolVar(&confirmVolumeRestore, "confirm-volume-restore", false, "Confirm final target PVC restore and data integrity after source Pods stopped")
	var snapshot string
	var maxRecords int
	var includeHistory bool
	inventory := &cobra.Command{
		Use: "inventory", Short: "Audit legacy SQLite backup metadata without changing or decrypting it",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()
			report, err := nativemigration.ReadLegacyInventory(ctx, snapshot, maxRecords, includeHistory)
			if err != nil {
				return err
			}
			return printJSON(cmd, report)
		},
	}
	inventory.Flags().StringVar(&snapshot, "database-snapshot", "", "Standalone legacy SQLite backup (never use a live database)")
	inventory.Flags().IntVar(&maxRecords, "max-records", 10000, "Maximum records per report section")
	inventory.Flags().BoolVar(&includeHistory, "include-deployments", false, "Include bounded redacted deployment history")
	native.AddCommand(plan, apply, status, rollback, activate, inventory)
	root.AddCommand(native)
	return root
}

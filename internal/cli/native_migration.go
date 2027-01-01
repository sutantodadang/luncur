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
	var applyPlanFile, rollbackPlanFile, routePlanFile, routeGateway, routeGatewayNamespace string
	var activationDryRun, restoredVolumes, confirmVolumeRestore bool
	var dryRun, planAll, statusAll, applyAll, rollbackAll, rollbackDryRun, routeDryRun, routeRemove, copyDryRun bool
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
	readPlanFile := func(path, name, namespace string) (nativemigration.Plan, error) {
		var reviewed nativemigration.Plan
		f, err := os.Open(path)
		if err != nil {
			return reviewed, err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		if err != nil {
			return reviewed, err
		}
		if len(raw) > 1<<20 {
			return reviewed, fmt.Errorf("migration plan exceeds 1 MiB")
		}
		if err = json.Unmarshal(raw, &reviewed); err != nil {
			return reviewed, fmt.Errorf("invalid migration plan JSON")
		}
		if reviewed.Request.Name != name || reviewed.Request.TargetNamespace != namespace {
			return reviewed, fmt.Errorf("plan destination does not match explicit command")
		}
		return reviewed, nil
	}
	readBatchFile := func(path, namespace, sourceNamespace string) (nativemigration.BatchPlan, error) {
		var batch nativemigration.BatchPlan
		f, err := os.Open(path)
		if err != nil {
			return batch, err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 8<<20+1))
		if err != nil {
			return batch, err
		}
		if len(raw) > 8<<20 {
			return batch, fmt.Errorf("batch migration plan exceeds 8 MiB")
		}
		if err = json.Unmarshal(raw, &batch); err != nil {
			return batch, fmt.Errorf("invalid batch migration plan JSON")
		}
		if batch.TargetNamespace != namespace || (sourceNamespace != "" && batch.SourceNamespace != sourceNamespace) {
			return batch, fmt.Errorf("batch plan destination does not match explicit command")
		}
		return batch, nil
	}
	hasBatchFailures := func(result nativemigration.BatchResult) bool {
		for _, item := range result.Items {
			if item.Error != "" {
				return true
			}
		}
		return false
	}
	plan := &cobra.Command{Use: "plan [APPLICATION]", Short: "Read-only migration inventory and reviewed plan fingerprint", Args: func(cmd *cobra.Command, args []string) error {
		if planAll {
			return cobra.NoArgs(cmd, args)
		}
		return cobra.ExactArgs(1)(cmd, args)
	}, RunE: func(cmd *cobra.Command, args []string) error {
		if planAll && (image != "" || releaseName != "" || workloadKind != "") {
			return fmt.Errorf("--all cannot be combined with --image, --release or --workload-kind; plan applications individually")
		}
		s, err := connect()
		if err != nil {
			return err
		}
		timeout := time.Minute
		if planAll {
			timeout = 5 * time.Minute
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
		defer cancel()
		if planAll {
			batch, err := s.PlanAll(ctx, request(""))
			if err != nil {
				return err
			}
			if err = printJSON(cmd, batch); err != nil {
				return err
			}
			for _, p := range batch.Plans {
				if len(p.Blockers) > 0 {
					return fmt.Errorf("migration blocked; inspect plan blockers")
				}
			}
			return nil
		}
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
	plan.Flags().BoolVar(&planAll, "all", false, "Plan every legacy-managed Deployment and CronJob in the source namespace")
	apply := &cobra.Command{Use: "apply [APPLICATION]", Short: "Create a suspended private Application only; never switch traffic", Args: func(cmd *cobra.Command, args []string) error {
		if applyAll {
			return cobra.NoArgs(cmd, args)
		}
		return cobra.ExactArgs(1)(cmd, args)
	}, RunE: func(cmd *cobra.Command, args []string) error {
		if applyAll {
			if applyPlanFile == "" || target == "" {
				return fmt.Errorf("--all requires --plan-file and --namespace")
			}
			if planID != "" || image != "" || releaseName != "" || workloadKind != "" || restoredVolumes {
				return fmt.Errorf("--all uses requests from the reviewed batch plan; do not pass per-application flags")
			}
			batch, err := readBatchFile(applyPlanFile, target, source)
			if err != nil {
				return err
			}
			s, err := connect()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			result, err := s.ApplyAll(ctx, batch, dryRun)
			if err != nil {
				return err
			}
			if err = printJSON(cmd, result); err != nil {
				return err
			}
			if hasBatchFailures(result) {
				return fmt.Errorf("batch apply incomplete; inspect results")
			}
			return nil
		}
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
	apply.Flags().BoolVar(&applyAll, "all", false, "Apply every reviewed plan in --plan-file after preflight")
	apply.Flags().StringVar(&applyPlanFile, "plan-file", "", "Reviewed batch plan JSON from plan --all")
	apply.Flags().StringVar(&planID, "plan-id", "", "Exact reviewed migration plan ID (single application)")
	apply.Flags().BoolVar(&dryRun, "dry-run", false, "Server-side dry-run; do not persist any object")
	status := &cobra.Command{Use: "status [APPLICATION]", Short: "Show migration identity and whether staging remains untouched", Args: func(cmd *cobra.Command, args []string) error {
		if statusAll {
			return cobra.NoArgs(cmd, args)
		}
		return cobra.ExactArgs(1)(cmd, args)
	}, RunE: func(cmd *cobra.Command, args []string) error {
		s, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
		defer cancel()
		if statusAll {
			results, err := s.StatusAll(ctx, target)
			if err != nil {
				return err
			}
			return printJSON(cmd, results)
		}
		result, err := s.Status(ctx, target, args[0])
		if err != nil {
			return err
		}
		return printJSON(cmd, result)
	}}
	status.Flags().BoolVar(&statusAll, "all", false, "Show every migration-managed staged or active Application in the target namespace")
	rollback := &cobra.Command{Use: "rollback [APPLICATION]", Short: "Abandon only untouched staging Applications by explicit UID or reviewed batch plan", Args: func(cmd *cobra.Command, args []string) error {
		if rollbackAll {
			return cobra.NoArgs(cmd, args)
		}
		return cobra.ExactArgs(1)(cmd, args)
	}, RunE: func(cmd *cobra.Command, args []string) error {
		if rollbackAll {
			if rollbackPlanFile == "" || target == "" {
				return fmt.Errorf("--all requires --plan-file and --namespace")
			}
			if uid != "" {
				return fmt.Errorf("--all uses plan-matched UIDs from live staging status; do not pass --uid")
			}
			batch, err := readBatchFile(rollbackPlanFile, target, source)
			if err != nil {
				return err
			}
			s, err := connect()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()
			result, err := s.RollbackAll(ctx, batch, rollbackDryRun)
			if err != nil {
				return err
			}
			if err = printJSON(cmd, result); err != nil {
				return err
			}
			if hasBatchFailures(result) {
				return fmt.Errorf("batch rollback incomplete; inspect results")
			}
			return nil
		}
		if rollbackDryRun {
			return fmt.Errorf("--dry-run is supported with --all only")
		}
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
	rollback.Flags().BoolVar(&rollbackAll, "all", false, "Roll back every untouched staging Application in --plan-file")
	rollback.Flags().StringVar(&rollbackPlanFile, "plan-file", "", "Reviewed batch plan JSON from plan --all")
	rollback.Flags().BoolVar(&rollbackDryRun, "dry-run", false, "Check batch rollback eligibility without deleting")
	rollback.Flags().StringVar(&uid, "uid", "", "Untouched staging Application UID (single application)")
	activate := &cobra.Command{Use: "activate APPLICATION", Short: "Restore reviewed replicas/HPA or schedule after legacy quiescence; no traffic switch", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if planFile == "" || uid == "" || target == "" {
			return fmt.Errorf("--plan-file, --namespace and --uid are required")
		}
		reviewed, err := readPlanFile(planFile, args[0], target)
		if err != nil {
			return err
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
	// Rollback after activation is deliberately separate from abandoning an
	// untouched staged Application. Neither command ever restarts legacy.
	var deactivatePlan, deactivateUID string
	var deactivateApply bool
	deactivate := &cobra.Command{
		Use: "deactivate APPLICATION", Short: "Quiesce a reviewed activated native migration; default dry-run",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if deactivatePlan == "" || deactivateUID == "" || target == "" || kubeContext == "" {
				return fmt.Errorf("--plan-file, --uid, --namespace and explicit --context are required")
			}
			reviewed, err := readPlanFile(deactivatePlan, args[0], target)
			if err != nil {
				return err
			}
			s, err := connect()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			result, err := s.Deactivate(ctx, reviewed, deactivateUID, !deactivateApply)
			if err != nil {
				return err
			}
			return printJSON(cmd, result)
		},
	}
	deactivate.Flags().StringVar(&deactivatePlan, "plan-file", "", "Reviewed migration plan JSON")
	deactivate.Flags().StringVar(&deactivateUID, "uid", "", "Reviewed active Application UID")
	deactivate.Flags().BoolVar(&deactivateApply, "apply", false, "Persist after server-side dry-run; does not restart source")
	var drainPlan, drainUID string
	verifyDrained := &cobra.Command{
		Use: "verify-drained APPLICATION", Short: "Read-only check that a deactivated native workload is drained",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if drainPlan == "" || drainUID == "" || target == "" || kubeContext == "" {
				return fmt.Errorf("--plan-file, --uid, --namespace and explicit --context are required")
			}
			reviewed, err := readPlanFile(drainPlan, args[0], target)
			if err != nil {
				return err
			}
			s, err := connect()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			result, err := s.VerifyDrained(ctx, reviewed, drainUID)
			if err != nil {
				return err
			}
			return printJSON(cmd, result)
		},
	}
	verifyDrained.Flags().StringVar(&drainPlan, "plan-file", "", "Reviewed migration plan JSON")
	verifyDrained.Flags().StringVar(&drainUID, "uid", "", "Reviewed deactivated Application UID")
	copyConfig := &cobra.Command{Use: "copy-config APPLICATION", Short: "Copy referenced legacy ConfigMaps and Secrets into the restricted target namespace", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if source == "" || target == "" {
			return fmt.Errorf("--source-namespace and --namespace are required")
		}
		if image != "" || releaseName != "" {
			return fmt.Errorf("copy-config does not use --image or --release")
		}
		s, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
		defer cancel()
		result, err := s.CopyConfig(ctx, request(args[0]), copyDryRun)
		if err != nil {
			return err
		}
		return printJSON(cmd, result)
	}}
	copyConfig.Flags().BoolVar(&copyDryRun, "dry-run", false, "Server-side dry-run; do not persist any ConfigMap or Secret")
	route := &cobra.Command{Use: "route APPLICATION", Short: "Attach or roll back a verified native Gateway route on an activated Application", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if routePlanFile == "" || uid == "" || target == "" {
			return fmt.Errorf("--plan-file, --namespace and --uid are required")
		}
		if routeRemove && routeGateway != "" {
			return fmt.Errorf("--remove does not accept --gateway")
		}
		if !routeRemove && routeGateway == "" {
			return fmt.Errorf("--gateway is required for route cutover")
		}
		reviewed, err := readPlanFile(routePlanFile, args[0], target)
		if err != nil {
			return err
		}
		s, err := connect()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
		defer cancel()
		var result nativemigration.RouteCutoverResult
		if routeRemove {
			result, err = s.RollbackRoute(ctx, reviewed, uid, routeDryRun)
		} else {
			result, err = s.CutoverRoute(ctx, reviewed, uid, routeGateway, routeGatewayNamespace, routeDryRun)
		}
		if err != nil {
			return err
		}
		return printJSON(cmd, result)
	}}
	route.Flags().StringVar(&routePlanFile, "plan-file", "", "Reviewed migration plan JSON from plan")
	route.Flags().StringVar(&uid, "uid", "", "Reviewed active Application UID")
	route.Flags().StringVar(&routeGateway, "gateway", "", "Existing target Gateway name")
	route.Flags().StringVar(&routeGatewayNamespace, "gateway-namespace", "", "Gateway namespace (target namespace by default)")
	route.Flags().BoolVar(&routeDryRun, "dry-run", false, "Server-side dry-run; do not change the Application route")
	route.Flags().BoolVar(&routeRemove, "remove", false, "Remove only a route recorded by migration route cutover")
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
	native.AddCommand(plan, apply, status, rollback, activate, deactivate, verifyDrained, inventory, copyConfig, route)
	root.AddCommand(native)
	return root
}

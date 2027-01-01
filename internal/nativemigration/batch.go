package nativemigration

import (
	"context"
	"fmt"
	"sort"

	"github.com/sutantodadang/luncur/internal/native"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

const maxBatchPlans = 100

// BatchPlan is a read-only collection of individual per-application plans.
// Each Plan keeps its own fingerprint and must still be applied explicitly.
type BatchPlan struct {
	Version         int    `json:"version"`
	SourceNamespace string `json:"sourceNamespace"`
	TargetNamespace string `json:"targetNamespace"`
	Plans           []Plan `json:"plans"`
}

type BatchItemResult struct {
	Name    string  `json:"name"`
	Kind    string  `json:"kind,omitempty"`
	PlanID  string  `json:"planID,omitempty"`
	UID     string  `json:"uid,omitempty"`
	Status  *Status `json:"status,omitempty"`
	Deleted bool    `json:"deleted,omitempty"`
	Error   string  `json:"error,omitempty"`
}

type BatchResult struct {
	DryRun          bool              `json:"dryRun"`
	SourceNamespace string            `json:"sourceNamespace"`
	TargetNamespace string            `json:"targetNamespace"`
	Items           []BatchItemResult `json:"items"`
}

// PlanAll discovers legacy-managed Deployments and CronJobs in the source
// namespace and builds a separate conservative plan for each. Per-application
// overrides (name, image, release and workload kind) must be supplied one at a
// time because they cannot be safely inferred for a whole namespace.
func (s Service) PlanAll(ctx context.Context, base Request) (BatchPlan, error) {
	out := BatchPlan{Version: 1, SourceNamespace: base.SourceNamespace, TargetNamespace: base.TargetNamespace, Plans: []Plan{}}
	if base.Name != "" || base.Image != "" || base.ReleaseName != "" || base.WorkloadKind != "" {
		return out, fmt.Errorf("namespace planning cannot use application name, image, release or workload kind; plan applications individually")
	}
	if err := base.validateNamespaces(); err != nil {
		return out, err
	}
	for _, namespace := range []string{base.SourceNamespace, base.TargetNamespace} {
		if _, err := s.Kube.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{}); err != nil {
			return out, fmt.Errorf("read namespace %s: %w", namespace, err)
		}
	}
	selector := "app.kubernetes.io/managed-by=luncur"
	deps, err := s.Kube.AppsV1().Deployments(base.SourceNamespace).List(ctx, metav1.ListOptions{LabelSelector: selector, Limit: 500})
	if err != nil {
		return out, fmt.Errorf("list legacy Deployments: %w", err)
	}
	if deps.Continue != "" {
		return out, fmt.Errorf("too many legacy Deployments; narrow migration namespace")
	}
	crons, err := s.Kube.BatchV1().CronJobs(base.SourceNamespace).List(ctx, metav1.ListOptions{LabelSelector: selector, Limit: 500})
	if err != nil {
		return out, fmt.Errorf("list legacy CronJobs: %w", err)
	}
	if crons.Continue != "" {
		return out, fmt.Errorf("too many legacy CronJobs; narrow migration namespace")
	}
	selected := map[string]string{}
	for i := range deps.Items {
		d := &deps.Items[i]
		if d.Labels["app.kubernetes.io/managed-by"] != "luncur" {
			continue
		}
		selected[d.Name] = "deployment"
	}
	for i := range crons.Items {
		c := &crons.Items[i]
		if c.Labels["app.kubernetes.io/managed-by"] != "luncur" {
			continue
		}
		if _, exists := selected[c.Name]; !exists {
			selected[c.Name] = "cron"
		}
	}
	if len(selected) > maxBatchPlans {
		return out, fmt.Errorf("too many legacy workloads (%d); migrate at most %d at a time", len(selected), maxBatchPlans)
	}
	names := make([]string, 0, len(selected))
	for name := range selected {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		req := base
		req.Name = name
		req.WorkloadKind = selected[name]
		p, err := s.Plan(ctx, req)
		if err != nil {
			return BatchPlan{}, fmt.Errorf("plan %s: %w", name, err)
		}
		out.Plans = append(out.Plans, p)
	}
	return out, nil
}

// StatusAll lists applications in the target namespace that are owned by the
// migration workflow, sorted by application name.
func (s Service) StatusAll(ctx context.Context, namespace string) ([]Status, error) {
	if err := targetValid(namespace, "migration-status"); err != nil {
		return nil, err
	}
	list, err := s.Dynamic.Resource(native.ApplicationGVR).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.SelectorFromSet(map[string]string{"app.kubernetes.io/managed-by": migrationManager}).String(),
		Limit:         500,
	})
	if err != nil {
		return nil, err
	}
	if list.GetContinue() != "" {
		return nil, fmt.Errorf("too many migration Applications; narrow target namespace")
	}
	out := make([]Status, 0, len(list.Items))
	for i := range list.Items {
		a := &list.Items[i]
		if a.GetAnnotations()[annotationPlan] == "" || a.GetLabels()["app.kubernetes.io/managed-by"] != migrationManager {
			continue
		}
		out = append(out, status(a))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func validateBatch(batch BatchPlan) ([]Plan, error) {
	if batch.Version != 1 || len(batch.Plans) == 0 || len(batch.Plans) > maxBatchPlans {
		return nil, fmt.Errorf("reviewed batch plan version 1 with 1-%d plans required", maxBatchPlans)
	}
	if err := (Request{SourceNamespace: batch.SourceNamespace, TargetNamespace: batch.TargetNamespace}).validateNamespaces(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	plans := make([]Plan, len(batch.Plans))
	copy(plans, batch.Plans)
	for i := range plans {
		p := &plans[i]
		if p.Request.SourceNamespace != batch.SourceNamespace || p.Request.TargetNamespace != batch.TargetNamespace {
			return nil, fmt.Errorf("batch plan %q namespace differs from batch namespaces", p.Request.Name)
		}
		if seen[p.Request.Name] {
			return nil, fmt.Errorf("duplicate application in batch plan: %s", p.Request.Name)
		}
		seen[p.Request.Name] = true
		if len(p.ID) != 64 || p.Version != 1 {
			return nil, fmt.Errorf("plan %q lacks a reviewed plan ID", p.Request.Name)
		}
	}
	sort.Slice(plans, func(i, j int) bool { return plans[i].Request.Name < plans[j].Request.Name })
	return plans, nil
}

func batchFailures(items []BatchItemResult) bool {
	for _, item := range items {
		if item.Error != "" {
			return true
		}
	}
	return false
}

// ApplyAll first completes server-side dry-run admission for every reviewed
// plan before creating any staging Application. A failure during the actual
// create loop stops further writes and reports which items were staged.
func (s Service) ApplyAll(ctx context.Context, batch BatchPlan, dryRun bool) (BatchResult, error) {
	out := BatchResult{DryRun: dryRun, SourceNamespace: batch.SourceNamespace, TargetNamespace: batch.TargetNamespace, Items: []BatchItemResult{}}
	plans, err := validateBatch(batch)
	if err != nil {
		return out, err
	}
	preflight := make([]BatchItemResult, 0, len(plans))
	for _, p := range plans {
		item := BatchItemResult{Name: p.Request.Name, Kind: p.Request.WorkloadKind, PlanID: p.ID}
		st, applyErr := s.Apply(ctx, p.Request, p.ID, true)
		if applyErr != nil {
			item.Error = applyErr.Error()
		} else {
			stCopy := st
			item.Status = &stCopy
			item.UID = st.UID
		}
		preflight = append(preflight, item)
	}
	if dryRun || batchFailures(preflight) {
		out.Items = preflight
		return out, nil
	}
	out.Items = make([]BatchItemResult, 0, len(plans))
	for _, p := range plans {
		item := BatchItemResult{Name: p.Request.Name, Kind: p.Request.WorkloadKind, PlanID: p.ID}
		st, applyErr := s.Apply(ctx, p.Request, p.ID, false)
		if applyErr != nil {
			item.Error = applyErr.Error()
			out.Items = append(out.Items, item)
			break
		}
		stCopy := st
		item.Status = &stCopy
		item.UID = st.UID
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// RollbackAll abandons only untouched staging Applications whose live plan ID
// still matches the reviewed batch. All items are checked before any delete.
func (s Service) RollbackAll(ctx context.Context, batch BatchPlan, dryRun bool) (BatchResult, error) {
	out := BatchResult{DryRun: dryRun, SourceNamespace: batch.SourceNamespace, TargetNamespace: batch.TargetNamespace, Items: []BatchItemResult{}}
	plans, err := validateBatch(batch)
	if err != nil {
		return out, err
	}
	preflight := make([]BatchItemResult, 0, len(plans))
	for _, p := range plans {
		item := BatchItemResult{Name: p.Request.Name, Kind: p.Request.WorkloadKind, PlanID: p.ID}
		st, statusErr := s.Status(ctx, batch.TargetNamespace, p.Request.Name)
		if statusErr != nil {
			item.Error = statusErr.Error()
		} else if st.PlanID != p.ID {
			item.Error = "target Application plan ID differs from reviewed batch"
		} else if !st.Staged {
			item.Error = "refusing rollback: staging Application changed or was activated"
		} else {
			stCopy := st
			item.Status = &stCopy
			item.UID = st.UID
		}
		preflight = append(preflight, item)
	}
	if dryRun || batchFailures(preflight) {
		out.Items = preflight
		return out, nil
	}
	out.Items = make([]BatchItemResult, 0, len(plans))
	for i, p := range plans {
		item := preflight[i]
		if err := s.Rollback(ctx, batch.TargetNamespace, p.Request.Name, item.UID); err != nil {
			item.Error = err.Error()
			out.Items = append(out.Items, item)
			break
		}
		item.Deleted = true
		out.Items = append(out.Items, item)
	}
	return out, nil
}

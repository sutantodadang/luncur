package nativemigration

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sutantodadang/luncur/internal/native"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

const annotationDeactivated = "luncur.dev/migration-deactivated"

// rollbackTarget identifies an activated migration without relying on a
// mutable name, current workload status, or a plan supplied by the API.
func (s Service) rollbackTarget(ctx context.Context, plan Plan, uid string) (*unstructured.Unstructured, map[string]any, error) {
	id := plan.ID
	if plan.Version != 1 || id == "" || uid == "" || plan.seal() != nil || id != plan.ID || len(plan.Blockers) != 0 || plan.Desired.Route != nil {
		return nil, nil, fmt.Errorf("valid reviewed plan and target UID required")
	}
	if plan.SourceUID == "" || plan.Desired.Replicas == nil {
		return nil, nil, fmt.Errorf("reviewed source identity and replica count required")
	}
	req := plan.Request
	if err := req.validate(); err != nil {
		return nil, nil, err
	}
	for ns, expected := range map[string]string{req.SourceNamespace: plan.SourceNamespaceUID, req.TargetNamespace: plan.TargetNamespaceUID} {
		obj, err := s.Kube.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
		if err != nil {
			return nil, nil, err
		}
		if expected == "" || string(obj.UID) != expected || obj.DeletionTimestamp != nil {
			return nil, nil, fmt.Errorf("migration namespace identity changed")
		}
	}
	app, err := s.Dynamic.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		return nil, nil, err
	}
	an := app.GetAnnotations()
	if app.GetDeletionTimestamp() != nil || string(app.GetUID()) != uid || app.GetResourceVersion() == "" ||
		app.GetLabels()["app.kubernetes.io/managed-by"] != migrationManager || an[annotationPlan] != id ||
		an[annotationSource] != req.SourceNamespace+"/"+req.Name || an["luncur.dev/migration-source-uid"] != plan.SourceUID ||
		an["luncur.dev/migration-target-namespace-uid"] != plan.TargetNamespaceUID ||
		an["luncur.dev/migration-staged"] != "false" {
		return nil, nil, fmt.Errorf("target is not the reviewed activated migration")
	}
	staged, err := stageObject(plan)
	if err != nil {
		return nil, nil, err
	}
	if an["luncur.dev/migration-staged-spec"] != staged.GetAnnotations()["luncur.dev/migration-staged-spec"] {
		return nil, nil, fmt.Errorf("target staging identity differs from reviewed plan")
	}
	spec, _, err := unstructured.NestedMap(staged.Object, "spec")
	return app, spec, err
}

func liveSpec(app *unstructured.Unstructured, expected map[string]any) bool {
	spec, found, err := unstructured.NestedMap(app.Object, "spec")
	return err == nil && found && sameSpec(spec, expected)
}

// Deactivate restores the reviewed inactive spec but retains identity,
// configuration, storage, and the fact that the migration was activated.
// It never restarts the source or claims that Pods/Jobs are drained.
func (s Service) Deactivate(ctx context.Context, plan Plan, uid string, dryRun bool) (Status, error) {
	app, inactive, err := s.rollbackTarget(ctx, plan, uid)
	if err != nil {
		return Status{}, err
	}
	if app.GetAnnotations()[annotationRoute] != "" {
		return Status{}, fmt.Errorf("withdraw the migration route before deactivation")
	}
	if app.GetAnnotations()[annotationDeactivated] == "true" && liveSpec(app, inactive) {
		out := status(app)
		out.DryRun = dryRun
		return out, nil
	}
	active, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&plan.Desired)
	if err != nil {
		return Status{}, err
	}
	if app.GetAnnotations()[annotationDeactivated] != "" || !liveSpec(app, active) {
		return Status{}, fmt.Errorf("active target settings changed; refuse automatic deactivation")
	}
	patch, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": uid},
		{"op": "test", "path": "/metadata/resourceVersion", "value": app.GetResourceVersion()},
		{"op": "replace", "path": "/spec", "value": inactive},
		{"op": "add", "path": "/metadata/annotations/luncur.dev~1migration-deactivated", "value": "true"},
	})
	if err != nil {
		return Status{}, err
	}
	r := s.Dynamic.Resource(native.ApplicationGVR).Namespace(plan.Request.TargetNamespace)
	accept := func(a *unstructured.Unstructured) bool {
		st := status(a)
		an := a.GetAnnotations()
		return st.UID == uid && st.PlanID == plan.ID && st.Namespace == plan.Request.TargetNamespace &&
			st.Name == plan.Request.Name && st.Source == plan.Request.SourceNamespace+"/"+plan.Request.Name &&
			st.Deactivated && an["luncur.dev/migration-source-uid"] == plan.SourceUID &&
			an["luncur.dev/migration-target-namespace-uid"] == plan.TargetNamespaceUID && liveSpec(a, inactive)
	}
	preview, err := r.Patch(ctx, plan.Request.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: migrationManager, DryRun: []string{metav1.DryRunAll}})
	if err != nil {
		return Status{}, fmt.Errorf("deactivation admission dry-run: %w", err)
	}
	if !accept(preview) {
		return Status{}, fmt.Errorf("admission changed deactivation; refusing to apply")
	}
	if dryRun {
		out := status(preview)
		out.DryRun = true
		return out, nil
	}
	updated, err := r.Patch(ctx, plan.Request.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: migrationManager})
	if err != nil {
		return Status{}, err
	}
	if !accept(updated) {
		return status(updated), fmt.Errorf("admission changed deactivation; inspect target immediately")
	}
	return status(updated), nil
}

// VerifyDrained is a point-in-time check of controller-managed children.
// External triggers, routes, independently submitted Jobs, and data integrity
// must still be checked by the administrator before source restart.
func (s Service) VerifyDrained(ctx context.Context, plan Plan, uid string) (Status, error) {
	app, inactive, err := s.rollbackTarget(ctx, plan, uid)
	if err != nil {
		return Status{}, err
	}
	if app.GetAnnotations()[annotationDeactivated] != "true" || app.GetAnnotations()[annotationRoute] != "" || !liveSpec(app, inactive) {
		return Status{}, fmt.Errorf("target is not the reviewed deactivated migration")
	}
	generation, found, err := unstructured.NestedInt64(app.Object, "status", "observedGeneration")
	phase, _, _ := unstructured.NestedString(app.Object, "status", "phase")
	if err != nil || !found || generation != app.GetGeneration() || generation == 0 || phase != "Suspended" {
		return Status{}, fmt.Errorf("wait for the native controller to observe deactivation")
	}
	req := plan.Request
	ns, name := req.TargetNamespace, "native-"+req.Name
	// A named HTTPRoute may remain briefly after route removal. Never declare
	// the target drained while it exists. NotFound also covers absent Gateway API.
	if _, err := s.Dynamic.Resource(schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}).Namespace(ns).Get(ctx, name, metav1.GetOptions{}); err == nil {
		return Status{}, fmt.Errorf("native HTTPRoute still exists")
	} else if !apierrors.IsNotFound(err) {
		return Status{}, err
	}
	hpas, err := s.Kube.AutoscalingV2().HorizontalPodAutoscalers(ns).List(ctx, metav1.ListOptions{Limit: 500})
	if err != nil {
		return Status{}, err
	}
	if hpas.Continue != "" {
		return Status{}, fmt.Errorf("too many HPAs to verify deactivation")
	}
	for _, hpa := range hpas.Items {
		if hpa.Name == name || hpa.Spec.ScaleTargetRef.Name == name {
			return Status{}, fmt.Errorf("native workload still has an HPA")
		}
	}
	owned := func(obj metav1.Object) bool {
		ref := metav1.GetControllerOf(obj)
		return obj.GetDeletionTimestamp() == nil && obj.GetUID() != "" && ref != nil &&
			ref.APIVersion == native.APIVersion && ref.Kind == native.Kind && ref.Name == req.Name && string(ref.UID) == uid
	}
	selector := labels.Set{"luncur.dev/application-uid": uid}.AsSelector().String()
	if plan.Desired.Cron != nil {
		cj, err := s.Kube.BatchV1().CronJobs(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return Status{}, err
		}
		if !owned(cj) || cj.Spec.JobTemplate.Labels["luncur.dev/application-uid"] != uid ||
			cj.Spec.JobTemplate.Spec.Template.Labels["luncur.dev/application-uid"] != uid || cj.Spec.Suspend == nil || !*cj.Spec.Suspend || len(cj.Status.Active) != 0 {
			return Status{}, fmt.Errorf("native CronJob is not suspended or still has active Jobs")
		}
		jobs, err := s.Kube.BatchV1().Jobs(ns).List(ctx, metav1.ListOptions{Limit: 500})
		if err != nil {
			return Status{}, err
		}
		if jobs.Continue != "" {
			return Status{}, fmt.Errorf("too many Jobs to verify deactivation")
		}
		for _, job := range jobs.Items {
			ref := metav1.GetControllerOf(&job)
			if job.Labels["luncur.dev/application-uid"] != uid && (ref == nil || ref.UID != cj.UID) {
				continue
			}
			terminal := false
			for _, c := range job.Status.Conditions {
				if c.Status == corev1.ConditionTrue && (c.Type == batchv1.JobComplete || c.Type == batchv1.JobFailed) {
					terminal = true
				}
			}
			if !terminal || job.Status.Active != 0 {
				return Status{}, fmt.Errorf("native scheduled Job still active")
			}
		}
	} else {
		dep, err := s.Kube.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return Status{}, err
		}
		if !owned(dep) || dep.Spec.Selector == nil || dep.Spec.Selector.MatchLabels["luncur.dev/application-uid"] != uid ||
			dep.Spec.Template.Labels["luncur.dev/application-uid"] != uid || dep.Spec.Replicas == nil || *dep.Spec.Replicas != 0 ||
			dep.Status.ObservedGeneration != dep.Generation || dep.Status.Replicas != 0 ||
			dep.Status.ReadyReplicas != 0 || dep.Status.AvailableReplicas != 0 {
			return Status{}, fmt.Errorf("native Deployment has not drained")
		}
		sets, err := s.Kube.AppsV1().ReplicaSets(ns).List(ctx, metav1.ListOptions{Limit: 500})
		if err != nil {
			return Status{}, err
		}
		if sets.Continue != "" {
			return Status{}, fmt.Errorf("too many ReplicaSets to verify deactivation")
		}
		for _, rs := range sets.Items {
			ref := metav1.GetControllerOf(&rs)
			if rs.Labels["luncur.dev/application-uid"] != uid && (ref == nil || ref.UID != dep.UID) {
				continue
			}
			if rs.Spec.Replicas == nil || *rs.Spec.Replicas != 0 || rs.Status.Replicas != 0 {
				return Status{}, fmt.Errorf("native ReplicaSet still has replicas")
			}
		}
	}
	pods, err := s.Kube.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector, Limit: 500})
	if err != nil {
		return Status{}, err
	}
	if pods.Continue != "" {
		return Status{}, fmt.Errorf("too many Pods to verify deactivation")
	}
	for _, pod := range pods.Items {
		if plan.Desired.Cron == nil || (pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed) {
			return Status{}, fmt.Errorf("native workload Pods still exist or are active")
		}
	}
	// Recheck the exact Application spec and revision after inspecting children.
	latest, err := s.Dynamic.Resource(native.ApplicationGVR).Namespace(ns).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		return Status{}, err
	}
	if latest.GetUID() != app.GetUID() || latest.GetResourceVersion() != app.GetResourceVersion() || latest.GetDeletionTimestamp() != nil {
		return Status{}, fmt.Errorf("target changed during drain check; retry")
	}
	out := status(latest)
	out.Drained = true
	return out, nil
}

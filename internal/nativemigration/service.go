package nativemigration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"

	"github.com/sutantodadang/luncur/internal/native"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// Service uses the caller's Kubernetes credentials. It never changes the
// source namespace and never creates/deletes user configuration or storage.
type Service struct {
	Kube    kubernetes.Interface
	Dynamic dynamic.Interface
}

func (s Service) Plan(ctx context.Context, req Request) (Plan, error) {
	return s.inventory(ctx, req, true)
}

func (s Service) inventory(ctx context.Context, req Request, checkTarget bool) (Plan, error) {
	if err := req.validate(); err != nil {
		return Plan{}, err
	}
	source, err := s.Kube.CoreV1().Namespaces().Get(ctx, req.SourceNamespace, metav1.GetOptions{})
	if err != nil {
		return Plan{}, fmt.Errorf("read source namespace: %w", err)
	}
	target, err := s.Kube.CoreV1().Namespaces().Get(ctx, req.TargetNamespace, metav1.GetOptions{})
	if err != nil {
		return Plan{}, fmt.Errorf("read target namespace: %w", err)
	}
	if source.UID == "" || target.UID == "" || source.UID == target.UID || source.DeletionTimestamp != nil || target.DeletionTimestamp != nil {
		return Plan{}, fmt.Errorf("distinct live namespaces required")
	}
	var p Plan
	if req.WorkloadKind == "cron" {
		cj, e := s.Kube.BatchV1().CronJobs(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
		if e != nil {
			return Plan{}, fmt.Errorf("read source CronJob: %w", e)
		}
		p = translateCron(req, cj)
		if _, e := s.Kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{}); e == nil {
			p.block("same-name legacy Deployment exists; disambiguate before cron migration")
		} else if !apierrors.IsNotFound(e) {
			return Plan{}, e
		}
	} else {
		p, err = s.deploymentPlan(ctx, req)
		if err != nil {
			return Plan{}, err
		}
		if _, e := s.Kube.BatchV1().CronJobs(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{}); e == nil {
			p.block("same-name legacy CronJob exists; disambiguate before deployment migration")
		} else if !apierrors.IsNotFound(e) {
			return Plan{}, e
		}
	}
	p.SourceNamespaceUID, p.TargetNamespaceUID = string(source.UID), string(target.UID)
	if target.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		p.block("target namespace must enforce restricted Pod Security")
	}
	if target.Labels["app.kubernetes.io/managed-by"] == "luncur" {
		p.block("target must not be managed by legacy Luncur")
	}
	if err := s.checkRelease(ctx, &p); err != nil {
		return Plan{}, err
	}
	if err := s.checkVolumes(ctx, &p); err != nil {
		return Plan{}, err
	}
	if err := s.checkRefs(ctx, &p); err != nil {
		return Plan{}, err
	}
	if checkTarget {
		if err := s.checkDestination(ctx, &p); err != nil {
			return Plan{}, err
		}
	}
	sort.Strings(p.Blockers)
	if err := p.seal(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

func (s Service) deploymentPlan(ctx context.Context, req Request) (Plan, error) {
	dep, err := s.Kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		return Plan{}, fmt.Errorf("read source Deployment (use --workload-kind=cron for a CronJob; job and model workloads require manual migration): %w", err)
	}
	svc, err := s.Kube.CoreV1().Services(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		svc = nil
	} else if err != nil {
		return Plan{}, fmt.Errorf("read source Service: %w", err)
	}
	hpas, err := s.Kube.AutoscalingV2().HorizontalPodAutoscalers(req.SourceNamespace).List(ctx, metav1.ListOptions{Limit: 500})
	if err != nil {
		return Plan{}, fmt.Errorf("inspect source HPAs: %w", err)
	}
	if hpas.Continue != "" {
		return Plan{}, fmt.Errorf("too many source HPAs; narrow migration namespace")
	}
	var hpa *autoscalingv2.HorizontalPodAutoscaler
	for _, item := range hpas.Items {
		if item.Spec.ScaleTargetRef.Kind == "Deployment" && item.Spec.ScaleTargetRef.Name == req.Name {
			if hpa != nil {
				return Plan{}, fmt.Errorf("multiple source HPAs target Deployment")
			}
			hpa = item.DeepCopy()
		}
	}
	p := translate(req, dep, svc, hpa)
	budgets, err := s.Kube.PolicyV1().PodDisruptionBudgets(req.SourceNamespace).List(ctx, metav1.ListOptions{Limit: 500})
	if err != nil {
		return Plan{}, fmt.Errorf("inspect source disruption budgets: %w", err)
	}
	if budgets.Continue != "" {
		return Plan{}, fmt.Errorf("too many source disruption budgets; narrow migration namespace")
	}
	for _, budget := range budgets.Items {
		selector, err := metav1.LabelSelectorAsSelector(budget.Spec.Selector)
		if err != nil {
			p.block("invalid source disruption budget selector")
			continue
		}
		if !selector.Matches(labels.Set(dep.Spec.Template.Labels)) {
			continue
		}
		standard := intstr.FromInt32(1)
		if p.SourcePDBVersion != "" || budget.Name != req.Name || budget.UID == "" || budget.DeletionTimestamp != nil ||
			budget.Spec.MinAvailable != nil || budget.Spec.MaxUnavailable == nil || *budget.Spec.MaxUnavailable != standard ||
			!reflect.DeepEqual(budget.Spec.Selector, &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": req.Name}}) ||
			(budget.Spec.UnhealthyPodEvictionPolicy != nil && *budget.Spec.UnhealthyPodEvictionPolicy != "IfHealthyBudget") {
			p.block("custom or overlapping source disruption budget requires manual migration")
			continue
		}
		p.SourcePDBVersion = fmt.Sprintf("%s:%d", budget.UID, budget.Generation)
	}
	return p, nil
}

// Select an independently published target Release for approver review.
// Never manufacture a Release or bypass publisher/approver admission.
// The UID and verified source digest are rechecked during apply and activation.
func (s Service) checkRelease(ctx context.Context, p *Plan) error {
	if p.Request.ReleaseName == "" {
		return nil
	}
	ref, spec, err := native.ReadRelease(ctx, s.Dynamic, p.Request.TargetNamespace, p.Request.ReleaseName)
	if apierrors.IsNotFound(err) {
		p.block("publish the matching target Release before migration")
		return nil
	}
	if err != nil {
		return fmt.Errorf("read valid target Release: %w", err)
	}
	if spec.Image != p.Desired.Image {
		p.block("target Release digest must match the verified source image exactly")
		return nil
	}
	p.Desired.Image = ""
	p.Desired.ReleaseRef = &ref
	return nil
}

// Compare explicitly provisioned destination configuration in memory. Only
// names/UIDs/resourceVersions are included in plan output; data never leaves
// the Kubernetes API client. This prevents a migration from inventing or
// transferring credentials into an unintended namespace.
func (s Service) checkRefs(ctx context.Context, p *Plan) error {
	type key struct{ kind, name string }
	seen := map[key]bool{}
	for _, group := range []struct {
		kind  string
		names []string
	}{
		{"ConfigMap", p.Desired.ConfigMapRefs}, {"Secret", p.Desired.SecretRefs}, {"Secret", p.Desired.ImagePullSecrets},
	} {
		for _, name := range group.names {
			if seen[key{group.kind, name}] {
				continue
			}
			seen[key{group.kind, name}] = true
			if name == "" {
				continue
			}
			ref := Reference{Kind: group.kind, Name: name}
			if group.kind == "ConfigMap" {
				a, err := s.Kube.CoreV1().ConfigMaps(p.Request.SourceNamespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					p.block("missing source ConfigMap " + name)
					continue
				}
				if err != nil {
					return fmt.Errorf("cannot read source ConfigMap %s", name)
				}
				b, err := s.Kube.CoreV1().ConfigMaps(p.Request.TargetNamespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					p.block("pre-provision target ConfigMap " + name)
					continue
				}
				if err != nil {
					return fmt.Errorf("cannot read target ConfigMap %s", name)
				}
				if a.DeletionTimestamp != nil || b.DeletionTimestamp != nil || !reflect.DeepEqual(a.Data, b.Data) || !reflect.DeepEqual(a.BinaryData, b.BinaryData) {
					p.block("ConfigMap differs or is terminating: " + name)
				}
				ref.SourceVersion, ref.TargetVersion = identity(a), identity(b)
			} else {
				a, err := s.Kube.CoreV1().Secrets(p.Request.SourceNamespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					p.block("missing source Secret " + name)
					continue
				}
				if err != nil {
					return fmt.Errorf("cannot read source Secret %s", name)
				}
				b, err := s.Kube.CoreV1().Secrets(p.Request.TargetNamespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					p.block("pre-provision target Secret " + name)
					continue
				}
				if err != nil {
					return fmt.Errorf("cannot read target Secret %s", name)
				}
				if !transferableSecret(a) || !transferableSecret(b) {
					p.block("unsupported Secret type or lifecycle: " + name)
				}
				if a.Type != b.Type || !reflect.DeepEqual(a.Data, b.Data) {
					p.block("Secret differs: " + name)
				}
				ref.SourceVersion, ref.TargetVersion = identity(a), identity(b)
			}
			if ref.SourceVersion == "" || ref.TargetVersion == "" {
				p.block("configuration reference lacks persisted identity: " + name)
			}
			p.References = append(p.References, ref)
		}
	}
	sort.Slice(p.References, func(i, j int) bool {
		if p.References[i].Kind != p.References[j].Kind {
			return p.References[i].Kind < p.References[j].Kind
		}
		return p.References[i].Name < p.References[j].Name
	})
	return nil
}

func identity(obj metav1.Object) string {
	if obj.GetUID() == "" || obj.GetResourceVersion() == "" {
		return ""
	}
	return string(obj.GetUID()) + ":" + obj.GetResourceVersion()
}
func transferableSecret(s *corev1.Secret) bool {
	return s.DeletionTimestamp == nil && (s.Type == corev1.SecretTypeOpaque || s.Type == corev1.SecretTypeDockerConfigJson || s.Type == corev1.SecretTypeDockercfg || s.Type == "")
}

func (s Service) checkDestination(ctx context.Context, p *Plan) error {
	// Known native child names are reserved. Do not implicitly adopt objects
	// in the target namespace, even if they appear compatible.
	for _, item := range []struct {
		gvr  schema.GroupVersionResource
		name string
	}{
		{native.ApplicationGVR, p.Request.Name},
		{schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}, "native-" + p.Request.Name},
		{schema.GroupVersionResource{Version: "v1", Resource: "services"}, "native-" + p.Request.Name},
		{schema.GroupVersionResource{Group: "autoscaling", Version: "v2", Resource: "horizontalpodautoscalers"}, "native-" + p.Request.Name},
		{schema.GroupVersionResource{Group: "policy", Version: "v1", Resource: "poddisruptionbudgets"}, "native-" + p.Request.Name},
		{schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}, "native-" + p.Request.Name},
		{schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}, "native-" + p.Request.Name},
	} {
		_, err := s.Dynamic.Resource(item.gvr).Namespace(p.Request.TargetNamespace).Get(ctx, item.name, metav1.GetOptions{})
		if err == nil {
			p.block("destination object already exists: " + item.gvr.Resource + "/" + item.name)
		} else if !apierrors.IsNotFound(err) {
			return fmt.Errorf("inspect destination %s: %w", item.gvr.Resource, err)
		}
	}
	return nil
}

func stageObject(p Plan) (*unstructured.Unstructured, error) {
	desired := p.Desired
	zero := int32(0)
	desired.Replicas, desired.Scaling, desired.Route = &zero, nil, nil
	if desired.Cron != nil {
		one := int32(1)
		desired.Replicas = &one
		cron := *desired.Cron
		cron.Suspended = true
		desired.Cron = &cron
	}
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&desired)
	if err != nil {
		return nil, err
	}
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.Kind,
		"metadata": map[string]any{
			"name": p.Request.Name, "namespace": p.Request.TargetNamespace,
			"annotations": map[string]any{annotationPlan: p.ID, annotationSource: p.Request.SourceNamespace + "/" + p.Request.Name, "luncur.dev/migration-source-uid": p.SourceUID, "luncur.dev/migration-target-namespace-uid": p.TargetNamespaceUID, "luncur.dev/migration-staged": "true"},
			"labels":      map[string]any{"app.kubernetes.io/managed-by": migrationManager},
		},
		"spec": spec,
	}}
	// Record a digest of only the staged spec (never Secret values). Rollback
	// refuses an edited or activated Application, even if scaled to zero again.
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	annotations := app.GetAnnotations()
	annotations["luncur.dev/migration-staged-spec"] = digest(raw)
	app.SetAnnotations(annotations)
	return app, nil
}

func digest(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

// Apply re-plans live state, compares the reviewed fingerprint, and POSTs
// one new suspended Application. No source, route, HPA, PVC or Secret write.
func (s Service) Apply(ctx context.Context, req Request, expected string, dryRun bool) (Status, error) {
	if len(expected) != 64 {
		return Status{}, fmt.Errorf("reviewed --plan-id required")
	}
	p, err := s.Plan(ctx, req)
	if err != nil {
		return Status{}, err
	}
	if p.ID != expected {
		return Status{}, fmt.Errorf("plan changed; review a fresh plan")
	}
	if len(p.Blockers) != 0 {
		return Status{}, fmt.Errorf("migration blocked; review plan blockers")
	}
	app, err := stageObject(p)
	if err != nil {
		return Status{}, err
	}
	r := s.Dynamic.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace)
	// Always preflight real admission. An admission controller may default
	// or mutate the request: refuse to submit if it changes the staged spec.
	preview, err := r.Create(ctx, app.DeepCopy(), metav1.CreateOptions{FieldManager: migrationManager, DryRun: []string{metav1.DryRunAll}})
	if err != nil {
		return Status{}, fmt.Errorf("stage admission dry-run: %w", err)
	}
	if !status(preview).Staged {
		return Status{}, fmt.Errorf("admission changed the staging spec; refusing to create")
	}
	if dryRun {
		return status(preview), nil
	}
	created, err := r.Create(ctx, app, metav1.CreateOptions{FieldManager: migrationManager})
	if err != nil {
		return Status{}, fmt.Errorf("stage Application: %w", err)
	}
	if !status(created).Staged {
		return status(created), fmt.Errorf("application created but admission changed staging spec; inspect %s/%s immediately", req.TargetNamespace, req.Name)
	}
	return status(created), nil
}

type Status struct {
	Namespace          string `json:"namespace"`
	Name               string `json:"name"`
	UID                string `json:"uid"`
	PlanID             string `json:"planID"`
	Source             string `json:"source"`
	Generation         int64  `json:"generation"`
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
	Replicas           int64  `json:"replicas"`
	Phase              string `json:"phase,omitempty"`
	Staged             bool   `json:"staged"`
	DryRun             bool   `json:"dryRun,omitempty"`
	Deactivated        bool   `json:"deactivated,omitempty"`
	Drained            bool   `json:"drained,omitempty"`
	Scheduled          bool   `json:"scheduled,omitempty"`
	ScheduleSuspended  bool   `json:"scheduleSuspended,omitempty"`
	Deleting           bool   `json:"deleting,omitempty"`
	Manager            string `json:"manager,omitempty"`
}

func status(a *unstructured.Unstructured) Status {
	an := a.GetAnnotations()
	replicas, hasReplicas, replicaErr := unstructured.NestedInt64(a.Object, "spec", "replicas")
	phase, _, _ := unstructured.NestedString(a.Object, "status", "phase")
	observed, _, _ := unstructured.NestedInt64(a.Object, "status", "observedGeneration")
	manager := a.GetLabels()["app.kubernetes.io/managed-by"]
	_, scaling, _ := unstructured.NestedFieldNoCopy(a.Object, "spec", "scaling")
	_, route, _ := unstructured.NestedFieldNoCopy(a.Object, "spec", "route")
	spec, _, _ := unstructured.NestedMap(a.Object, "spec")
	kind, _, _ := unstructured.NestedString(a.Object, "spec", "kind")
	scheduled := kind == "cron"
	suspended, _, _ := unstructured.NestedBool(a.Object, "spec", "cron", "suspended")
	inactive := (!scheduled && replicas == 0) || (scheduled && suspended && replicas == 1)
	raw, err := json.Marshal(spec)
	reviewedInactive := err == nil && replicaErr == nil && hasReplicas && a.GetDeletionTimestamp() == nil &&
		a.GetLabels()["app.kubernetes.io/managed-by"] == migrationManager &&
		an["luncur.dev/migration-staged-spec"] == digest(raw) && inactive && !scaling && !route
	staged := reviewedInactive && an["luncur.dev/migration-staged"] == "true" && a.GetGeneration() == 1
	deactivated := reviewedInactive && an["luncur.dev/migration-staged"] == "false" && an[annotationDeactivated] == "true"
	return Status{Deactivated: deactivated, Namespace: a.GetNamespace(), Name: a.GetName(), UID: string(a.GetUID()), PlanID: an[annotationPlan], Source: an[annotationSource], Generation: a.GetGeneration(), ObservedGeneration: observed, Replicas: replicas, Phase: phase, Staged: staged, Scheduled: scheduled, ScheduleSuspended: suspended, Deleting: a.GetDeletionTimestamp() != nil, Manager: manager}
}

func (s Service) Status(ctx context.Context, namespace, name string) (Status, error) {
	if err := targetValid(namespace, name); err != nil {
		return Status{}, err
	}
	a, err := s.Dynamic.Resource(native.ApplicationGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Status{}, err
	}
	if a.GetAnnotations()[annotationPlan] == "" || a.GetLabels()["app.kubernetes.io/managed-by"] != migrationManager {
		return Status{}, fmt.Errorf("not an Application staged by migration")
	}
	return status(a), nil
}

const runtimeListPageSize = 500

// listAllApplications walks every page. It restarts once on an expired
// continue token, rejects non-advancing cursors and inconsistent snapshots.
func (s Service) listAllApplications(ctx context.Context) ([]unstructured.Unstructured, error) {
	for attempt := 0; attempt < 2; attempt++ {
		var out []unstructured.Unstructured
		cursor := ""
		seen := map[string]bool{}
		rv := ""
		expired := false
		for {
			opts := metav1.ListOptions{Limit: runtimeListPageSize}
			if cursor != "" {
				opts.Continue = cursor
			}
			list, err := s.Dynamic.Resource(native.ApplicationGVR).List(ctx, opts)
			if apierrors.IsResourceExpired(err) || apierrors.IsGone(err) {
				expired = true
				break
			}
			if err != nil {
				return nil, fmt.Errorf("list applications: %w", err)
			}
			if list == nil {
				return nil, fmt.Errorf("list applications returned no page")
			}
			pageRV := list.GetResourceVersion()
			if rv == "" && pageRV != "" {
				rv = pageRV
			} else if rv != "" && pageRV != "" && pageRV != rv {
				return nil, fmt.Errorf("application list snapshot changed across pages")
			}
			out = append(out, list.Items...)
			next := list.GetContinue()
			if next == "" {
				return out, nil
			}
			if next == cursor || seen[next] {
				return nil, fmt.Errorf("application list cursor did not advance")
			}
			seen[next] = true
			cursor = next
		}
		if expired && attempt == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			continue
		}
		if expired {
			return nil, fmt.Errorf("application list cursor expired")
		}
	}
	return nil, fmt.Errorf("application list could not be read")
}

// ListStatuses lists migration-managed Applications across namespaces for a
// read-only dashboard view. It never adopts or changes unrelated Applications.
func (s Service) ListStatuses(ctx context.Context) ([]Status, error) {
	items, err := s.listAllApplications(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(items))
	for i := range items {
		a := &items[i]
		if a.GetAnnotations()[annotationPlan] == "" || a.GetLabels()["app.kubernetes.io/managed-by"] != migrationManager {
			continue
		}
		out = append(out, status(a))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// ListRuntimeStatuses lists every Application carrying a legacy source
// annotation, regardless of which controller manages it. Duplicate sources
// are rejected as ambiguous so callers never guess a target.
func (s Service) ListRuntimeStatuses(ctx context.Context) ([]Status, error) {
	items, err := s.listAllApplications(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(items))
	seen := map[string]bool{}
	for i := range items {
		a := &items[i]
		if a.GetAnnotations()[annotationSource] == "" {
			continue
		}
		st := status(a)
		if seen[st.Source] {
			return nil, fmt.Errorf("ambiguous native source mapping %s", st.Source)
		}
		seen[st.Source] = true
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func targetValid(namespace, name string) error {
	// Use the same namespace/name policy as Plan; a dummy distinct source
	// avoids granting these commands broader scope.
	source := "migration-source-validation"
	if namespace == source {
		source = "migration-source-check"
	}
	return (Request{SourceNamespace: source, TargetNamespace: namespace, Name: name}).validate()
}

// Rollback only abandons an untouched, never-activated staging Application.
// The UID and RV preconditions protect against name reuse and concurrent edits.
// Foreground GC may remove its native children, never the legacy source.
func (s Service) Rollback(ctx context.Context, namespace, name, expectedUID string) error {
	if err := targetValid(namespace, name); err != nil {
		return err
	}
	if expectedUID == "" {
		return fmt.Errorf("explicit --uid from migration status required")
	}
	r := s.Dynamic.Resource(native.ApplicationGVR).Namespace(namespace)
	ns, err := s.Kube.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		a, err := r.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !status(a).Staged || a.GetAnnotations()[annotationPlan] == "" || string(a.GetUID()) != expectedUID || a.GetResourceVersion() == "" {
			return fmt.Errorf("refusing rollback: wrong UID or staging Application changed/activated")
		}
		if string(ns.UID) != a.GetAnnotations()["luncur.dev/migration-target-namespace-uid"] {
			return fmt.Errorf("target namespace identity changed")
		}
		uid := types.UID(expectedUID)
		rv := a.GetResourceVersion()
		policy := metav1.DeletePropagationForeground
		lastErr = r.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}, PropagationPolicy: &policy})
		if lastErr == nil {
			return nil
		}
		// The controller may write status between Get and Delete. Retry only
		// a conflict after revalidating the untouched staged object.
		if !apierrors.IsConflict(lastErr) {
			return lastErr
		}
	}
	return lastErr
}

// Activate restores the reviewed desired replica count/HPA on an untouched
// staging Application, only after the legacy Deployment has been stopped
// by its own owner and no legacy Pods remain. Traffic remains private.
// The caller must freeze concurrent deployment/config/scale operations;
// Kubernetes cannot transact across all source and destination objects.
func (s Service) Activate(ctx context.Context, reviewed Plan, expectedUID string, dryRun bool, volumesConfirmed bool) (Status, error) {
	expectedID := reviewed.ID
	if reviewed.Version != 1 || expectedID == "" || expectedUID == "" {
		return Status{}, fmt.Errorf("reviewed plan and target UID required")
	}
	if err := reviewed.seal(); err != nil || reviewed.ID != expectedID || len(reviewed.Blockers) > 0 {
		return Status{}, fmt.Errorf("invalid or blocked reviewed plan")
	}
	if reviewed.Desired.Replicas == nil || (*reviewed.Desired.Replicas == 0 && reviewed.Desired.Scaling == nil) || reviewed.Desired.Route != nil || reviewed.Desired.Cron != nil && reviewed.Desired.Cron.Suspended {
		return Status{}, fmt.Errorf("reviewed plan has no active workload or unexpectedly contains a route")
	}
	if len(reviewed.Desired.VolumeMounts) > 0 && (!reviewed.Request.RestoredVolumes || !volumesConfirmed) {
		return Status{}, fmt.Errorf("verify final PVC restore after source quiescence and explicitly confirm it before activation")
	}
	req := reviewed.Request
	if err := req.validate(); err != nil {
		return Status{}, err
	}
	r := s.Dynamic.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace)
	app, err := r.Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		return Status{}, err
	}
	st := status(app)
	if !st.Staged || st.PlanID != expectedID || st.UID != expectedUID || app.GetResourceVersion() == "" {
		return Status{}, fmt.Errorf("target is not the untouched staging Application for this reviewed plan")
	}
	// Verify even metadata that status does not show, including the namespace
	// identity. Do not proceed after same-name source/target recreation.
	current, err := s.inventory(ctx, req, false)
	if err != nil {
		return Status{}, err
	}
	if len(current.Blockers) > 0 || current.SourceUID != reviewed.SourceUID || current.SourceNamespaceUID != reviewed.SourceNamespaceUID || current.TargetNamespaceUID != reviewed.TargetNamespaceUID || current.SourceImage != reviewed.SourceImage || current.SourceServiceVersion != reviewed.SourceServiceVersion || !reflect.DeepEqual(current.References, reviewed.References) || !reflect.DeepEqual(current.VolumeClaims, reviewed.VolumeClaims) {
		return Status{}, fmt.Errorf("source, target or configuration changed; do not activate")
	}
	if current.SourcePDBVersion != "" && current.SourcePDBVersion != reviewed.SourcePDBVersion {
		return Status{}, fmt.Errorf("source disruption budget changed; do not activate")
	}
	if reviewed.Desired.Cron != nil {
		if err := s.verifyCronStopped(ctx, req, reviewed.SourceUID); err != nil {
			return Status{}, err
		}
	} else if current.Desired.Replicas == nil || *current.Desired.Replicas != 0 || current.Desired.Scaling != nil || current.SourceHPAVersion != "" {
		return Status{}, fmt.Errorf("stop legacy scaling and remove its HPA through the legacy owner before activation")
	}
	// Scaling to zero and removing the HPA are the only intentional changes.
	// Compare the rest of the supported workload contract to the review.
	before, after := reviewed.Desired, current.Desired
	before.Replicas, before.Scaling = nil, nil
	after.Replicas, after.Scaling = nil, nil
	if before.Cron != nil && after.Cron != nil {
		a, b := *before.Cron, *after.Cron
		a.Suspended, b.Suspended = false, false
		before.Cron, after.Cron = &a, &b
	}
	if !reflect.DeepEqual(before, after) {
		return Status{}, fmt.Errorf("legacy workload settings changed; re-plan migration")
	}
	if reviewed.Desired.Cron == nil {
		pods, err := s.Kube.CoreV1().Pods(req.SourceNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + req.Name, Limit: 1})
		if err != nil {
			return Status{}, fmt.Errorf("inspect legacy Pods: %w", err)
		}
		if len(pods.Items) != 0 || pods.Continue != "" {
			return Status{}, fmt.Errorf("legacy Pods still exist; wait for termination before activation")
		}
	}
	// Recheck the stage payload against data in the reviewed plan rather than
	// trusting only the annotational fingerprint on the live object.
	expected, err := stageObject(reviewed)
	if err != nil {
		return Status{}, err
	}
	if status(expected).PlanID != st.PlanID || expected.GetAnnotations()["luncur.dev/migration-staged-spec"] != app.GetAnnotations()["luncur.dev/migration-staged-spec"] || app.GetAnnotations()["luncur.dev/migration-target-namespace-uid"] != reviewed.TargetNamespaceUID || app.GetAnnotations()["luncur.dev/migration-source-uid"] != reviewed.SourceUID {
		return Status{}, fmt.Errorf("staging identity differs from reviewed plan")
	}
	desired, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&reviewed.Desired)
	if err != nil {
		return Status{}, err
	}
	patch, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": expectedUID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": app.GetResourceVersion()},
		{"op": "replace", "path": "/spec", "value": desired},
		{"op": "replace", "path": "/metadata/annotations/luncur.dev~1migration-staged", "value": "false"},
	})
	if err != nil {
		return Status{}, err
	}
	preview, err := r.Patch(ctx, req.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: migrationManager, DryRun: []string{metav1.DryRunAll}})
	if err != nil {
		return Status{}, fmt.Errorf("activation dry-run: %w", err)
	}
	spec, _, _ := unstructured.NestedMap(preview.Object, "spec")
	if !sameSpec(spec, desired) {
		return Status{}, fmt.Errorf("admission changed activation spec; refusing to activate")
	}
	if dryRun {
		return status(preview), nil
	}
	activated, err := r.Patch(ctx, req.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: migrationManager})
	if err != nil {
		return Status{}, fmt.Errorf("activate Application: %w", err)
	}
	spec, _, _ = unstructured.NestedMap(activated.Object, "spec")
	if !sameSpec(spec, desired) {
		return status(activated), fmt.Errorf("activation admitted an unexpected spec; inspect target immediately")
	}
	return status(activated), nil
}

func sameSpec(a, b map[string]any) bool {
	left, e1 := json.Marshal(a)
	right, e2 := json.Marshal(b)
	return e1 == nil && e2 == nil && string(left) == string(right)
}

func (s Service) checkVolumes(ctx context.Context, p *Plan) error {
	for _, m := range p.Desired.VolumeMounts {
		a, err := s.Kube.CoreV1().PersistentVolumeClaims(p.Request.SourceNamespace).Get(ctx, m.ClaimName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			p.block("source PVC missing: " + m.ClaimName)
			continue
		}
		if err != nil {
			return fmt.Errorf("read source PVC %s: %w", m.ClaimName, err)
		}
		b, err := s.Kube.CoreV1().PersistentVolumeClaims(p.Request.TargetNamespace).Get(ctx, m.ClaimName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			p.block("restore and pre-provision target PVC: " + m.ClaimName)
			continue
		}
		if err != nil {
			return fmt.Errorf("read target PVC %s: %w", m.ClaimName, err)
		}
		if !boundFilesystem(a) || !boundFilesystem(b) || a.UID == b.UID || a.Spec.VolumeName == b.Spec.VolumeName {
			p.block("PVCs must be distinct, Bound filesystem claims backed by different PVs: " + m.ClaimName)
		}
		if !m.ReadOnly && !hasAccess(b, corev1.ReadWriteOnce, corev1.ReadWriteMany, corev1.ReadWriteOncePod) {
			p.block("target PVC does not advertise writable access: " + m.ClaimName)
		}
		multi := p.Desired.Replicas != nil && *p.Desired.Replicas > 1 || p.Desired.Scaling != nil && p.Desired.Scaling.MaxReplicas > 1
		if multi && !hasAccess(b, corev1.ReadOnlyMany, corev1.ReadWriteMany) {
			p.block("multi-replica restored PVC requires RWX or ROX access: " + m.ClaimName)
		}
		sourceCap, targetCap := a.Status.Capacity[corev1.ResourceStorage], b.Status.Capacity[corev1.ResourceStorage]
		sourceReq := a.Spec.Resources.Requests[corev1.ResourceStorage]
		if sourceCap.Sign() <= 0 || targetCap.Cmp(sourceCap) < 0 || targetCap.Cmp(sourceReq) < 0 {
			p.block("target PVC capacity is insufficient: " + m.ClaimName)
		}
		p.VolumeClaims = append(p.VolumeClaims, VolumeClaim{Name: m.ClaimName, SourceIdentity: identity(a), TargetIdentity: identity(b), SourcePV: a.Spec.VolumeName, TargetPV: b.Spec.VolumeName, SourceCapacity: sourceCap.String(), TargetCapacity: targetCap.String()})
	}
	return nil
}
func boundFilesystem(p *corev1.PersistentVolumeClaim) bool {
	return p.DeletionTimestamp == nil && identity(p) != "" && p.Status.Phase == corev1.ClaimBound && p.Spec.VolumeName != "" && (p.Spec.VolumeMode == nil || *p.Spec.VolumeMode == corev1.PersistentVolumeFilesystem)
}

func hasAccess(p *corev1.PersistentVolumeClaim, modes ...corev1.PersistentVolumeAccessMode) bool {
	for _, a := range p.Spec.AccessModes {
		for _, m := range modes {
			if a == m {
				return true
			}
		}
	}
	return false
}

func (s Service) verifyCronStopped(ctx context.Context, req Request, uid string) error {
	cj, err := s.Kube.BatchV1().CronJobs(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if string(cj.UID) != uid || cj.Spec.Suspend == nil || !*cj.Spec.Suspend || len(cj.Status.Active) != 0 {
		return fmt.Errorf("suspend source CronJob and wait for active Jobs before activation")
	}
	jobs, err := s.Kube.BatchV1().Jobs(req.SourceNamespace).List(ctx, metav1.ListOptions{Limit: 500})
	if err != nil {
		return err
	}
	if jobs.Continue != "" {
		return fmt.Errorf("too many source Jobs to verify quiescence")
	}
	for _, j := range jobs.Items {
		owner := metav1.GetControllerOf(&j)
		if j.Labels["app.kubernetes.io/name"] != req.Name && (owner == nil || string(owner.UID) != uid) {
			continue
		}
		done := false
		for _, c := range j.Status.Conditions {
			if c.Status == corev1.ConditionTrue && (c.Type == batchv1.JobComplete || c.Type == batchv1.JobFailed) {
				done = true
			}
		}
		if !done || j.Status.Active != 0 {
			return fmt.Errorf("legacy scheduled or manual Job still active")
		}
	}
	pods, err := s.Kube.CoreV1().Pods(req.SourceNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + req.Name, Limit: 500})
	if err != nil {
		return err
	}
	if pods.Continue != "" {
		return fmt.Errorf("too many source Pods to verify quiescence")
	}
	for _, pod := range pods.Items {
		if pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
			return fmt.Errorf("legacy CronJob Pod still active")
		}
	}
	return nil
}

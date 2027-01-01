package nativemigration

import (
	"context"
	"fmt"
	"reflect"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ConfigCopyResult contains only names and identities, never config values.
type ConfigCopyResult struct {
	DryRun          bool             `json:"dryRun"`
	SourceNamespace string           `json:"sourceNamespace"`
	TargetNamespace string           `json:"targetNamespace"`
	Items           []ConfigCopyItem `json:"items"`
	Warnings        []string         `json:"warnings"`
}

type ConfigCopyItem struct {
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	Action        string `json:"action"`
	SourceVersion string `json:"sourceVersion"`
	TargetVersion string `json:"targetVersion,omitempty"`
}

type configRef struct {
	kind string
	name string
}

// CopyConfig copies only ConfigMaps, Secrets and image pull Secrets directly
// referenced by the supported legacy workload shape into the restricted target
// namespace. It is create-only, dry-run aware and never overwrites or prints
// configuration values.
func (s Service) CopyConfig(ctx context.Context, req Request, dryRun bool) (ConfigCopyResult, error) {
	out := ConfigCopyResult{DryRun: dryRun, SourceNamespace: req.SourceNamespace, TargetNamespace: req.TargetNamespace, Items: []ConfigCopyItem{}, Warnings: []string{
		"Copied configuration remains in the target namespace after migration rollback; review access policies and manage its lifecycle explicitly.",
		"Values are never printed, but the caller must already have read access to source config and create access in the target namespace.",
	}}
	if err := req.validate(); err != nil {
		return out, err
	}
	source, err := s.Kube.CoreV1().Namespaces().Get(ctx, req.SourceNamespace, metav1.GetOptions{})
	if err != nil {
		return out, fmt.Errorf("read source namespace: %w", err)
	}
	target, err := s.Kube.CoreV1().Namespaces().Get(ctx, req.TargetNamespace, metav1.GetOptions{})
	if err != nil {
		return out, fmt.Errorf("read target namespace: %w", err)
	}
	if source.UID == "" || target.UID == "" || source.UID == target.UID || source.DeletionTimestamp != nil || target.DeletionTimestamp != nil {
		return out, fmt.Errorf("distinct live namespaces required")
	}
	if target.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		return out, fmt.Errorf("target namespace must enforce restricted Pod Security")
	}
	if target.Labels["app.kubernetes.io/managed-by"] == "luncur" {
		return out, fmt.Errorf("target must not be managed by legacy Luncur")
	}
	refs, err := s.configRefs(ctx, req)
	if err != nil {
		return out, err
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].kind != refs[j].kind {
			return refs[i].kind < refs[j].kind
		}
		return refs[i].name < refs[j].name
	})
	for _, ref := range refs {
		item, err := s.copyConfigRef(ctx, req, ref, dryRun)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

func (s Service) configRefs(ctx context.Context, req Request) ([]configRef, error) {
	var podSpec corev1.PodSpec
	if req.WorkloadKind == "cron" {
		cj, err := s.Kube.BatchV1().CronJobs(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("read source CronJob: %w", err)
		}
		if cj.Labels["app.kubernetes.io/managed-by"] != "luncur" || cj.Labels["app.kubernetes.io/name"] != req.Name || cj.UID == "" || cj.DeletionTimestamp != nil {
			return nil, fmt.Errorf("source must be a live legacy Luncur-managed CronJob")
		}
		if _, err := s.Kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{}); err == nil {
			return nil, fmt.Errorf("same-name legacy Deployment exists; disambiguate before copying configuration")
		} else if !apierrors.IsNotFound(err) {
			return nil, err
		}
		podSpec = cj.Spec.JobTemplate.Spec.Template.Spec
	} else {
		dep, err := s.Kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("read source Deployment: %w", err)
		}
		if dep.Labels["app.kubernetes.io/managed-by"] != "luncur" || dep.Labels["app.kubernetes.io/name"] != req.Name || dep.UID == "" || dep.DeletionTimestamp != nil {
			return nil, fmt.Errorf("source must be a live legacy Luncur-managed Deployment")
		}
		if _, err := s.Kube.BatchV1().CronJobs(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{}); err == nil {
			return nil, fmt.Errorf("same-name legacy CronJob exists; disambiguate before copying configuration")
		} else if !apierrors.IsNotFound(err) {
			return nil, err
		}
		podSpec = dep.Spec.Template.Spec
	}
	if len(podSpec.Containers) != 1 {
		return nil, fmt.Errorf("exactly one application container is supported")
	}
	seen := map[configRef]bool{}
	var refs []configRef
	add := func(kind, name string) error {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return fmt.Errorf("invalid configuration reference name")
		}
		ref := configRef{kind: kind, name: name}
		if !seen[ref] {
			seen[ref] = true
			refs = append(refs, ref)
		}
		return nil
	}
	counts := map[string]int{}
	for _, env := range podSpec.Containers[0].EnvFrom {
		if env.Prefix != "" || (env.ConfigMapRef != nil) == (env.SecretRef != nil) {
			return nil, fmt.Errorf("unsupported envFrom prefix or reference")
		}
		if env.ConfigMapRef != nil {
			if env.ConfigMapRef.Optional != nil && *env.ConfigMapRef.Optional {
				return nil, fmt.Errorf("optional ConfigMap envFrom cannot be copied safely")
			}
			if err := add("ConfigMap", env.ConfigMapRef.Name); err != nil {
				return nil, err
			}
		} else {
			if env.SecretRef.Optional != nil && *env.SecretRef.Optional {
				return nil, fmt.Errorf("optional Secret envFrom cannot be copied safely")
			}
			if err := add("Secret", env.SecretRef.Name); err != nil {
				return nil, err
			}
		}
	}
	for _, pull := range podSpec.ImagePullSecrets {
		if err := add("Secret", pull.Name); err != nil {
			return nil, err
		}
	}
	for _, ref := range refs {
		counts[ref.kind]++
	}
	for kind, count := range counts {
		if count > 32 {
			return nil, fmt.Errorf("too many %s references", kind)
		}
	}
	return refs, nil
}

func (s Service) copyConfigRef(ctx context.Context, req Request, ref configRef, dryRun bool) (ConfigCopyItem, error) {
	item := ConfigCopyItem{Kind: ref.kind, Name: ref.name, Action: "unchanged"}
	if ref.kind == "ConfigMap" {
		src, err := s.Kube.CoreV1().ConfigMaps(req.SourceNamespace).Get(ctx, ref.name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return item, fmt.Errorf("missing source ConfigMap %s", ref.name)
		}
		if err != nil {
			return item, fmt.Errorf("read source ConfigMap %s: %w", ref.name, err)
		}
		if src.DeletionTimestamp != nil {
			return item, fmt.Errorf("source ConfigMap is terminating: %s", ref.name)
		}
		item.SourceVersion = identity(src)
		dst, err := s.Kube.CoreV1().ConfigMaps(req.TargetNamespace).Get(ctx, ref.name, metav1.GetOptions{})
		if err == nil {
			if dst.DeletionTimestamp != nil || !sameConfigMap(src, dst) {
				return item, fmt.Errorf("target ConfigMap exists with different data or lifecycle: %s", ref.name)
			}
			item.TargetVersion = identity(dst)
			return item, nil
		}
		if !apierrors.IsNotFound(err) {
			return item, fmt.Errorf("read target ConfigMap %s: %w", ref.name, err)
		}
		desired := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ref.name, Namespace: req.TargetNamespace},
			Data:       copyMap(src.Data), BinaryData: copyBytesMap(src.BinaryData), Immutable: copyBoolPtr(src.Immutable),
		}
		created, err := s.createConfigMap(ctx, desired, dryRun)
		if err != nil {
			return item, err
		}
		if dryRun {
			item.Action = "wouldCreate"
		} else {
			item.Action = "created"
		}
		item.TargetVersion = identity(created)
		return item, nil
	}
	src, err := s.Kube.CoreV1().Secrets(req.SourceNamespace).Get(ctx, ref.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return item, fmt.Errorf("missing source Secret %s", ref.name)
	}
	if err != nil {
		return item, fmt.Errorf("read source Secret %s: %w", ref.name, err)
	}
	if !transferableSecret(src) {
		return item, fmt.Errorf("unsupported Secret type or lifecycle: %s", ref.name)
	}
	item.SourceVersion = identity(src)
	dst, err := s.Kube.CoreV1().Secrets(req.TargetNamespace).Get(ctx, ref.name, metav1.GetOptions{})
	if err == nil {
		if !transferableSecret(dst) || dst.Type != src.Type || !reflect.DeepEqual(dst.Data, src.Data) {
			return item, fmt.Errorf("target Secret exists with different data or type: %s", ref.name)
		}
		item.TargetVersion = identity(dst)
		return item, nil
	}
	if !apierrors.IsNotFound(err) {
		return item, fmt.Errorf("read target Secret %s: %w", ref.name, err)
	}
	desired := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: ref.name, Namespace: req.TargetNamespace},
		Type:       src.Type,
		Data:       copyBytesMap(src.Data),
		Immutable:  copyBoolPtr(src.Immutable),
	}
	created, err := s.createSecret(ctx, desired, dryRun)
	if err != nil {
		return item, err
	}
	if dryRun {
		item.Action = "wouldCreate"
	} else {
		item.Action = "created"
	}
	item.TargetVersion = identity(created)
	return item, nil
}

func (s Service) createConfigMap(ctx context.Context, desired *corev1.ConfigMap, dryRun bool) (*corev1.ConfigMap, error) {
	client := s.Kube.CoreV1().ConfigMaps(desired.Namespace)
	preview, err := client.Create(ctx, desired.DeepCopy(), metav1.CreateOptions{FieldManager: migrationManager, DryRun: []string{metav1.DryRunAll}})
	if err != nil {
		return nil, fmt.Errorf("target ConfigMap admission failed: %s: %w", desired.Name, err)
	}
	if !sameConfigMap(desired, preview) {
		return nil, fmt.Errorf("admission changed target ConfigMap; refusing to create: %s", desired.Name)
	}
	if dryRun {
		return preview, nil
	}
	created, err := client.Create(ctx, desired, metav1.CreateOptions{FieldManager: migrationManager})
	if err != nil {
		return nil, fmt.Errorf("create target ConfigMap %s: %w", desired.Name, err)
	}
	if !sameConfigMap(desired, created) {
		return nil, fmt.Errorf("admission changed created target ConfigMap; inspect immediately: %s", desired.Name)
	}
	return created, nil
}

func (s Service) createSecret(ctx context.Context, desired *corev1.Secret, dryRun bool) (*corev1.Secret, error) {
	client := s.Kube.CoreV1().Secrets(desired.Namespace)
	preview, err := client.Create(ctx, desired.DeepCopy(), metav1.CreateOptions{FieldManager: migrationManager, DryRun: []string{metav1.DryRunAll}})
	if err != nil {
		return nil, fmt.Errorf("target Secret admission failed: %s: %w", desired.Name, err)
	}
	if !sameSecret(desired, preview) {
		return nil, fmt.Errorf("admission changed target Secret; refusing to create: %s", desired.Name)
	}
	if dryRun {
		return preview, nil
	}
	created, err := client.Create(ctx, desired, metav1.CreateOptions{FieldManager: migrationManager})
	if err != nil {
		return nil, fmt.Errorf("create target Secret %s: %w", desired.Name, err)
	}
	if !sameSecret(desired, created) {
		return nil, fmt.Errorf("admission changed created target Secret; inspect immediately: %s", desired.Name)
	}
	return created, nil
}

func sameConfigMap(a, b *corev1.ConfigMap) bool {
	return a.DeletionTimestamp == nil && b.DeletionTimestamp == nil &&
		reflect.DeepEqual(a.Data, b.Data) && reflect.DeepEqual(a.BinaryData, b.BinaryData) &&
		reflect.DeepEqual(a.Immutable, b.Immutable)
}

func sameSecret(a, b *corev1.Secret) bool {
	return a.DeletionTimestamp == nil && b.DeletionTimestamp == nil &&
		a.Type == b.Type && reflect.DeepEqual(a.Data, b.Data) && reflect.DeepEqual(a.Immutable, b.Immutable)
}

func copyMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copyBytesMap(in map[string][]byte) map[string][]byte {
	if in == nil {
		return nil
	}
	out := make(map[string][]byte, len(in))
	for k, v := range in {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

func copyBoolPtr(in *bool) *bool {
	if in == nil {
		return nil
	}
	v := *in
	return &v
}

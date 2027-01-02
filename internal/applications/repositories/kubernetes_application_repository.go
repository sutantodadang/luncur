package repositories

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativebuild"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

type KubernetesRepository struct {
	Client dynamic.Interface
}

func (r *KubernetesRepository) resource(namespace string) dynamic.ResourceInterface {
	return r.Client.Resource(native.ApplicationGVR).Namespace(namespace)
}

func (r *KubernetesRepository) List(ctx context.Context, scope authservices.Scope, cursor string, limit int) ([]unstructured.Unstructured, string, error) {
	if r.Client == nil {
		return nil, "", fmt.Errorf("kubernetes client unavailable")
	}
	opts := metav1.ListOptions{Limit: int64(limit)}
	if cursor != "" {
		opts.Continue = cursor
	}
	list, err := r.resource(scope.Namespace).List(ctx, opts)
	if err != nil {
		return nil, "", err
	}
	return list.Items, list.GetContinue(), nil
}

func (r *KubernetesRepository) Get(ctx context.Context, scope authservices.Scope) (*unstructured.Unstructured, error) {
	if r.Client == nil {
		return nil, fmt.Errorf("kubernetes client unavailable")
	}
	return r.resource(scope.Namespace).Get(ctx, scope.Name, metav1.GetOptions{})
}

func (r *KubernetesRepository) Change(ctx context.Context, req ChangeRequest) (*unstructured.Unstructured, error) {
	if r.Client == nil {
		return nil, fmt.Errorf("kubernetes client unavailable")
	}
	res := r.resource(req.Scope.Namespace)
	if req.Operation == "create" {
		var obj unstructured.Unstructured
		obj.SetUnstructuredContent(req.Payload)
		if obj.GetName() == "" {
			obj.SetName(req.Scope.Name)
		}
		if obj.GetNamespace() == "" {
			obj.SetNamespace(req.Scope.Namespace)
		}
		if obj.GetAPIVersion() == "" {
			obj.SetAPIVersion(native.APIVersion)
		}
		if obj.GetKind() == "" {
			obj.SetKind(native.Kind)
		}
		return res.Create(ctx, &obj, metav1.CreateOptions{FieldManager: "luncur"})
	}
	if req.UID == "" || req.ResourceVersion == "" {
		return nil, fmt.Errorf("%w: uid and resourceVersion required", apierrors.NewBadRequest("precondition required"))
	}
	obj, err := res.Get(ctx, req.Scope.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	if string(obj.GetUID()) != req.UID {
		return nil, apierrors.NewConflict(native.ApplicationGVR.GroupResource(), req.Scope.Name, fmt.Errorf("uid changed"))
	}
	if obj.GetResourceVersion() != req.ResourceVersion {
		return nil, apierrors.NewConflict(native.ApplicationGVR.GroupResource(), req.Scope.Name, fmt.Errorf("resourceVersion changed"))
	}
	if req.Operation == "delete" {
		uid, rv := obj.GetUID(), obj.GetResourceVersion()
		if err := res.Delete(ctx, req.Scope.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil {
			return nil, err
		}
		return obj, nil
	}
	spec, found, err := unstructured.NestedMap(obj.Object, "spec")
	if err != nil {
		return nil, err
	}
	if !found || spec == nil {
		spec = map[string]any{}
	}
	specPatch := map[string]any{}
	payloadSpec := req.Payload
	if nested, ok := req.Payload["spec"].(map[string]any); ok {
		payloadSpec = nested
	}
	switch req.Operation {
	case "build":
		// Build is a dedicated submission, never an Application spec patch.
		if _, hasSpec := req.Payload["spec"].(map[string]any); hasSpec {
			for k := range payloadSpec {
				switch k {
				case "gitURL", "commit", "context", "repository", "timeoutSeconds":
				default:
					return nil, apierrors.NewBadRequest("build payload has unsupported application fields")
				}
			}
		} else {
			for k := range req.Payload {
				switch k {
				case "gitURL", "commit", "context", "repository", "timeoutSeconds", "gitHost", "attempt":
				default:
					return nil, apierrors.NewBadRequest("build payload has unsupported application fields")
				}
			}
		}
		gitHost, _ := req.Payload["gitHost"].(string)
		attempt, _ := req.Payload["attempt"].(string)
		var spec nativebuild.Spec
		spec.GitURL, _ = payloadSpec["gitURL"].(string)
		spec.Commit, _ = payloadSpec["commit"].(string)
		spec.Context, _ = payloadSpec["context"].(string)
		spec.Repository, _ = payloadSpec["repository"].(string)
		switch v := payloadSpec["timeoutSeconds"].(type) {
		case float64:
			spec.TimeoutSeconds = int64(v)
		case int64:
			spec.TimeoutSeconds = v
		case int:
			spec.TimeoutSeconds = int64(v)
		}
		result, err := nativebuild.SubmitBuild(ctx, r.Client, nativebuild.SubmitOptions{
			Namespace: req.Scope.Namespace, GitHost: gitHost, Spec: spec, Attempt: attempt, Apply: true,
		})
		if err != nil {
			if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsInvalid(err) || apierrors.IsConflict(err) {
				return nil, err
			}
			return nil, apierrors.NewBadRequest(err.Error())
		}
		_ = result
		return obj, nil
	case "deploy":
		image, _ := payloadSpec["image"].(string)
		if strings.TrimSpace(image) == "" || len(image) > 512 || strings.ContainsAny(image, " \t\r\n") {
			return nil, fmt.Errorf("%w: deploy requires a valid image", apierrors.NewBadRequest("invalid image"))
		}
		for k := range payloadSpec {
			if k != "image" {
				return nil, fmt.Errorf("%w: unsupported deploy field %q", apierrors.NewBadRequest("unsupported field"), k)
			}
		}
		if _, protected := spec["releaseRef"]; protected {
			return nil, apierrors.NewConflict(native.ApplicationGVR.GroupResource(), req.Scope.Name, fmt.Errorf("application uses a protected release"))
		}
		spec["image"] = image
		specPatch["image"] = image
	case "scale":
		raw, ok := payloadSpec["replicas"]
		if !ok {
			return nil, fmt.Errorf("%w: scale requires replicas", apierrors.NewBadRequest("replicas required"))
		}
		var replicas int64
		switch v := raw.(type) {
		case float64:
			if v != float64(int64(v)) {
				return nil, fmt.Errorf("%w: replicas must be an integer", apierrors.NewBadRequest("invalid replicas"))
			}
			replicas = int64(v)
		case int:
			replicas = int64(v)
		case int64:
			replicas = v
		default:
			return nil, fmt.Errorf("%w: replicas must be an integer", apierrors.NewBadRequest("invalid replicas"))
		}
		if replicas < 0 || replicas > 1000 {
			return nil, fmt.Errorf("%w: replicas out of range", apierrors.NewBadRequest("invalid replicas"))
		}
		if _, hasScaling := spec["scaling"]; hasScaling {
			return nil, fmt.Errorf("%w: manual scale is rejected while autoscaling is configured", apierrors.NewBadRequest("autoscaling active"))
		}
		for k := range payloadSpec {
			if k != "replicas" {
				return nil, fmt.Errorf("%w: unsupported scale field %q", apierrors.NewBadRequest("unsupported field"), k)
			}
		}
		spec["replicas"] = replicas
		specPatch["replicas"] = replicas
	case "references":
		changed := false
		for _, field := range []string{"configMapRefs", "secretRefs", "imagePullSecrets"} {
			raw, exists := payloadSpec[field]
			if !exists {
				continue
			}
			list, ok := raw.([]any)
			if !ok {
				if ss, ok2 := raw.([]string); ok2 {
					list = make([]any, 0, len(ss))
					for _, v := range ss {
						list = append(list, v)
					}
				} else {
					return nil, fmt.Errorf("%w: %s must be a list", apierrors.NewBadRequest("invalid reference list"), field)
				}
			}
			if len(list) > 32 {
				return nil, fmt.Errorf("%w: too many references", apierrors.NewBadRequest("too many references"))
			}
			clean := make([]any, 0, len(list))
			for _, item := range list {
				name, ok := item.(string)
				if !ok || name == "" || len(name) > 253 || strings.ContainsAny(name, " \t\r\n/\\") {
					return nil, fmt.Errorf("%w: invalid %s entry", apierrors.NewBadRequest("invalid reference"), field)
				}
				clean = append(clean, name)
			}
			spec[field] = clean
			specPatch[field] = clean
			changed = true
		}
		if !changed {
			return nil, fmt.Errorf("%w: references requires a reference list", apierrors.NewBadRequest("no references provided"))
		}
		for k := range payloadSpec {
			if k != "configMapRefs" && k != "secretRefs" && k != "imagePullSecrets" {
				return nil, fmt.Errorf("%w: unsupported references field %q", apierrors.NewBadRequest("unsupported field"), k)
			}
		}
	case "promote", "rollback":
		refName, refUID, err := releaseSelection(req.Payload)
		if err != nil {
			return nil, err
		}
		release, err := r.Client.Resource(native.ReleaseGVR).Namespace(req.Scope.Namespace).Get(ctx, refName, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		if release.GetDeletionTimestamp() != nil || release.GetUID() == "" {
			return nil, fmt.Errorf("%w: release is terminating or not persisted", apierrors.NewBadRequest("invalid release"))
		}
		if refUID != "" && string(release.GetUID()) != refUID {
			return nil, apierrors.NewConflict(native.ReleaseGVR.GroupResource(), refName, fmt.Errorf("release uid changed"))
		}
		// Validate the immutable release contents before selecting it.
		if _, _, specErr := native.ReadRelease(ctx, r.Client, req.Scope.Namespace, refName); specErr != nil {
			return nil, fmt.Errorf("%w: %v", apierrors.NewBadRequest("invalid release"), specErr)
		}
		delete(spec, "image")
		spec["releaseRef"] = map[string]any{"name": release.GetName(), "uid": string(release.GetUID())}
		specPatch["image"] = nil
		specPatch["releaseRef"] = spec["releaseRef"]
	case "patch":
		allowed := map[string]bool{"image": true, "replicas": true, "configMapRefs": true, "secretRefs": true, "imagePullSecrets": true}
		for k, v := range payloadSpec {
			if !allowed[k] {
				return nil, fmt.Errorf("%w: unsupported patch field %q", apierrors.NewBadRequest("unsupported field"), k)
			}
			spec[k] = v
			specPatch[k] = v
		}
	default:
		return nil, fmt.Errorf("%w: unsupported operation %q", apierrors.NewBadRequest("unsupported operation"), req.Operation)
	}
	patchDoc := map[string]any{
		"metadata": map[string]any{"uid": string(obj.GetUID()), "resourceVersion": obj.GetResourceVersion()},
		"spec":     specPatch,
	}
	raw, err := json.Marshal(patchDoc)
	if err != nil {
		return nil, err
	}
	return res.Patch(ctx, req.Scope.Name, types.MergePatchType, raw, metav1.PatchOptions{FieldManager: "luncur"})
}

func releaseSelection(payload map[string]any) (string, string, error) {
	name, uid := "", ""
	if ref, ok := payload["releaseRef"].(map[string]any); ok {
		name, _ = ref["name"].(string)
		uid, _ = ref["uid"].(string)
	}
	if name == "" {
		name, _ = payload["release"].(string)
	}
	if name == "" {
		name, _ = payload["releaseName"].(string)
	}
	if uid == "" {
		uid, _ = payload["uid"].(string)
	}
	if uid == "" {
		uid, _ = payload["releaseUID"].(string)
	}
	if name == "" {
		return "", "", fmt.Errorf("%w: release name required", apierrors.NewBadRequest("release required"))
	}
	return name, uid, nil
}

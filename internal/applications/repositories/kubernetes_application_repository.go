package repositories

import (
	"context"
	"fmt"

	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	"github.com/sutantodadang/luncur/internal/native"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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
		return res.Create(ctx, &obj, metav1.CreateOptions{FieldManager: "luncur"})
	}
	obj, err := res.Get(ctx, req.Scope.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	if req.UID != "" && string(obj.GetUID()) != req.UID {
		return nil, apierrors.NewConflict(native.ApplicationGVR.GroupResource(), req.Scope.Name, fmt.Errorf("uid changed"))
	}
	if req.ResourceVersion != "" && obj.GetResourceVersion() != req.ResourceVersion {
		return nil, apierrors.NewConflict(native.ApplicationGVR.GroupResource(), req.Scope.Name, fmt.Errorf("resourceVersion changed"))
	}
	switch req.Operation {
	case "delete":
		uid, rv := obj.GetUID(), obj.GetResourceVersion()
		return obj, res.Delete(ctx, req.Scope.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
	case "deploy", "scale", "references", "build", "promote", "rollback", "patch":
		spec, found, err := unstructured.NestedMap(obj.Object, "spec")
		if err != nil || !found {
			spec = map[string]any{}
		}
		for k, v := range req.Payload {
			if k == "spec" {
				if nested, ok := v.(map[string]any); ok {
					for sk, sv := range nested {
						spec[sk] = sv
					}
				}
				continue
			}
			spec[k] = v
		}
		updated := obj.DeepCopy()
		updated.Object["spec"] = spec
		return res.Update(ctx, updated, metav1.UpdateOptions{FieldManager: "luncur"})
	default:
		return nil, fmt.Errorf("unsupported operation %q", req.Operation)
	}
}

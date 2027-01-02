package services

import (
	"context"
	"fmt"

	"github.com/sutantodadang/luncur/internal/applications/repositories"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)

type RepositoryFactory func(ctx context.Context, scope authservices.Scope) (repositories.Repository, error)

type NativeApplicationService struct {
	Repositories RepositoryFactory
}

func NewNativeApplicationService(factory RepositoryFactory) *NativeApplicationService {
	return &NativeApplicationService{Repositories: factory}
}

func viewOf(obj *unstructured.Unstructured) View {
	v := View{
		Namespace: obj.GetNamespace(), Name: obj.GetName(), UID: string(obj.GetUID()),
		ResourceVersion: obj.GetResourceVersion(), Generation: obj.GetGeneration(),
	}
	image, _, _ := unstructured.NestedString(obj.Object, "spec", "image")
	v.Image = image
	kind, _, _ := unstructured.NestedString(obj.Object, "spec", "kind")
	v.Kind = kind
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	v.Phase = phase
	observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
	v.ObservedGeneration = observed
	desired, _, _ := unstructured.NestedInt64(obj.Object, "status", "desiredReplicas")
	v.DesiredReplicas = desired
	replicas, hasReplicas, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	if !hasReplicas {
		replicas = 1
	}
	v.Replicas = replicas
	available, _, _ := unstructured.NestedInt64(obj.Object, "status", "availableReplicas")
	v.AvailableReplicas = available
	if items, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions"); len(items) > 0 {
		v.Conditions = items
	}
	v.Stale = v.ObservedGeneration < v.Generation
	return v
}

func (s *NativeApplicationService) repo(ctx context.Context, scope authservices.Scope) (repositories.Repository, error) {
	if s.Repositories == nil {
		return nil, fmt.Errorf("repository factory unavailable")
	}
	return s.Repositories(ctx, scope)
}

func (s *NativeApplicationService) List(ctx context.Context, scope authservices.Scope, cursor string, limit int) (Page, error) {
	if scope.Namespace == "" {
		return Page{}, fmt.Errorf("%w: namespace required", ErrInvalid)
	}
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	r, err := s.repo(ctx, scope)
	if err != nil {
		return Page{}, err
	}
	items, next, err := r.List(ctx, scope, cursor, limit)
	if err != nil {
		return Page{}, err
	}
	out := Page{Items: make([]View, 0, len(items)), Continue: next}
	for i := range items {
		out.Items = append(out.Items, viewOf(&items[i]))
	}
	return out, nil
}

func (s *NativeApplicationService) Get(ctx context.Context, scope authservices.Scope) (View, error) {
	if scope.Namespace == "" || scope.Name == "" {
		return View{}, fmt.Errorf("%w: namespace and name required", ErrInvalid)
	}
	r, err := s.repo(ctx, scope)
	if err != nil {
		return View{}, err
	}
	obj, err := r.Get(ctx, scope)
	if err != nil {
		return View{}, err
	}
	return viewOf(obj), nil
}

func (s *NativeApplicationService) Change(ctx context.Context, c Change) (View, error) {
	switch c.Operation {
	case "create", "deploy", "scale", "references", "build", "promote", "rollback", "delete", "patch":
	default:
		return View{}, fmt.Errorf("%w: unsupported operation", ErrInvalid)
	}
	if c.Scope.Namespace == "" {
		return View{}, fmt.Errorf("%w: namespace required", ErrInvalid)
	}
	if c.Operation != "create" && (c.UID == "" || c.ResourceVersion == "") {
		return View{}, fmt.Errorf("%w: uid and resourceVersion preconditions are required", ErrInvalid)
	}
	r, err := s.repo(ctx, c.Scope)
	if err != nil {
		return View{}, err
	}
	obj, err := r.Change(ctx, repositories.ChangeRequest{
		Scope: c.Scope, UID: c.UID, ResourceVersion: c.ResourceVersion,
		Operation: c.Operation, Payload: c.Payload, IdempotencyKey: c.IdempotencyKey,
	})
	if apierrors.IsConflict(err) {
		return View{}, ErrConflict
	}
	if apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
		return View{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err != nil {
		return View{}, err
	}
	if c.Operation == "delete" {
		return View{Namespace: obj.GetNamespace(), Name: obj.GetName(), UID: string(obj.GetUID()), ResourceVersion: obj.GetResourceVersion()}, nil
	}
	return viewOf(obj), nil
}

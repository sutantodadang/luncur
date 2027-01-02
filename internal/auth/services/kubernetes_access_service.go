package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/sutantodadang/luncur/internal/auth/repositories"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrUnavailable     = errors.New("authorization unavailable")
)

type KubernetesAccessService struct {
	Identities repositories.IdentityRepository
}

func NewKubernetesAccessService(identities repositories.IdentityRepository) *KubernetesAccessService {
	return &KubernetesAccessService{Identities: identities}
}

var selfSubjectAccessReviewGVR = schema.GroupVersionResource{Group: "authorization.k8s.io", Version: "v1", Resource: "selfsubjectaccessreviews"}

func (s *KubernetesAccessService) Authorize(ctx context.Context, r *http.Request, scope Scope) (dynamic.Interface, error) {
	if s.Identities == nil {
		return nil, ErrUnavailable
	}
	client, err := s.Identities.Client(ctx, r)
	if err != nil {
		return nil, ErrUnauthenticated
	}
	if client == nil {
		return nil, ErrUnavailable
	}
	if scope.Namespace == "" || scope.Resource == "" || scope.Verb == "" {
		return nil, fmt.Errorf("%w: namespace, resource and verb scope required", ErrForbidden)
	}
	attrs := map[string]any{
		"namespace": scope.Namespace,
		"verb":      scope.Verb,
		"group":     scope.Group,
		"resource":  scope.Resource,
	}
	if scope.Subresource != "" {
		attrs["subresource"] = scope.Subresource
	}
	if scope.Name != "" {
		attrs["name"] = scope.Name
	}
	review := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "authorization.k8s.io/v1",
		"kind":       "SelfSubjectAccessReview",
		"spec":       map[string]any{"resourceAttributes": attrs},
	}}
	result, err := client.Resource(selfSubjectAccessReviewGVR).Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		switch {
		case apierrors.IsUnauthorized(err):
			return nil, ErrUnauthenticated
		case apierrors.IsForbidden(err):
			return nil, fmt.Errorf("%w: kubernetes authorization denied", ErrForbidden)
		default:
			return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	}
	allowed, found, err := unstructured.NestedBool(result.Object, "status", "allowed")
	if err != nil || !found {
		return nil, fmt.Errorf("%w: authorization review returned no decision", ErrUnavailable)
	}
	if !allowed {
		return nil, fmt.Errorf("%w: kubernetes permission denied", ErrForbidden)
	}
	return client, nil
}

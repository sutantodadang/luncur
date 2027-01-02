package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/sutantodadang/luncur/internal/auth/repositories"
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
	// Final Kubernetes operations are executed under the caller-bound client;
	// Kubernetes RBAC remains authoritative for each request.
	if scope.Namespace == "" {
		return nil, fmt.Errorf("%w: namespace scope required", ErrForbidden)
	}
	return client, nil
}

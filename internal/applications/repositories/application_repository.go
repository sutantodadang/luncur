// Package repositories defines storage contracts for native applications.
package repositories

import (
	"context"

	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type ChangeRequest struct {
	Scope           authservices.Scope
	UID             string
	ResourceVersion string
	Operation       string
	Payload         map[string]any
	IdempotencyKey  string
}

type Repository interface {
	List(ctx context.Context, scope authservices.Scope, cursor string, limit int) ([]unstructured.Unstructured, string, error)
	Get(ctx context.Context, scope authservices.Scope) (*unstructured.Unstructured, error)
	Change(ctx context.Context, req ChangeRequest) (*unstructured.Unstructured, error)
}

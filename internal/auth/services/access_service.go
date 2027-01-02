package services

import (
	"context"
	"net/http"

	"k8s.io/client-go/dynamic"
)

type Scope struct {
	Namespace   string
	Group       string
	Resource    string
	Subresource string
	Verb        string
	Name        string
}

// AccessService authorizes one caller request and returns a Kubernetes client
// scoped to that caller. Authorization errors are distinguishable by callers.
type AccessService interface {
	Authorize(ctx context.Context, r *http.Request, scope Scope) (dynamic.Interface, error)
}

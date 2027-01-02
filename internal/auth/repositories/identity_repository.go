package repositories

import (
	"context"
	"net/http"

	"k8s.io/client-go/dynamic"
)

// IdentityRepository constructs a Kubernetes client bound to the caller's
// credential. It must never use server credentials, impersonation or auth
// plugins from the request.
type IdentityRepository interface {
	Client(ctx context.Context, r *http.Request) (dynamic.Interface, error)
}

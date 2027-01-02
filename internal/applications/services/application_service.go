// Package services implements native application orchestration.
package services

import (
	"context"
	"errors"

	authservices "github.com/sutantodadang/luncur/internal/auth/services"
)

type View struct {
	Namespace          string `json:"namespace"`
	Name               string `json:"name"`
	UID                string `json:"uid"`
	ResourceVersion    string `json:"resourceVersion,omitempty"`
	Image              string `json:"image,omitempty"`
	Kind               string `json:"kind,omitempty"`
	Generation         int64  `json:"generation"`
	ObservedGeneration int64  `json:"observedGeneration"`
	Phase              string `json:"phase,omitempty"`
	DesiredReplicas    int64  `json:"desiredReplicas"`
	Replicas           int64  `json:"replicas"`
	AvailableReplicas  int64  `json:"availableReplicas"`
	Conditions         []any  `json:"conditions,omitempty"`
	Stale              bool   `json:"stale,omitempty"`
}

type Page struct {
	Items    []View `json:"items"`
	Continue string `json:"continue,omitempty"`
}

type Change struct {
	Scope           authservices.Scope
	UID             string
	ResourceVersion string
	Operation       string
	Payload         map[string]any
	IdempotencyKey  string
}

var (
	ErrInvalid  = errors.New("invalid request")
	ErrConflict = errors.New("conflict")
	ErrOverload = errors.New("too many requests")
)

type ApplicationService interface {
	List(ctx context.Context, scope authservices.Scope, cursor string, limit int) (Page, error)
	Get(ctx context.Context, scope authservices.Scope) (View, error)
	Change(ctx context.Context, c Change) (View, error)
}

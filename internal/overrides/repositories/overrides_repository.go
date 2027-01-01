// Package repositories defines manifest override persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

// Repository persists per-app strategic-merge-patch overrides keyed by kind.
type Repository interface {
	SetOverride(ctx context.Context, appID int64, kind, patchJSON string) error
	ListOverrides(ctx context.Context, appID int64) (map[string]string, error)
	DeleteOverride(ctx context.Context, appID int64, kind string) error
}

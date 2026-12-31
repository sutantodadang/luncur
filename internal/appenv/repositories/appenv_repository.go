// Package repositories defines app environment variable persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

// Repository persists per-app sealed environment variables keyed by env key.
type Repository interface {
	SetEnv(ctx context.Context, appID int64, key string, sealed []byte) error
	UnsetEnv(ctx context.Context, appID int64, key string) error
	ReplaceEnv(ctx context.Context, appID int64, vars map[string][]byte) error
	ListEnv(ctx context.Context, appID int64) (map[string][]byte, error)
}

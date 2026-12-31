// Package repositories defines persistent volume persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

// Volume is a per-app persistent volume: a single RWO PersistentVolumeClaim
// mounted into the app's Deployment at Path.
type Volume struct {
	ID        int64
	AppID     int64
	Name      string
	Path      string
	SizeGB    int
	CreatedAt string
}

// Repository persists per-app volumes.
type Repository interface {
	ListByApp(ctx context.Context, appID int64) ([]Volume, error)
	Insert(ctx context.Context, appID int64, name, path string, sizeGB int) (int64, error)
	Update(ctx context.Context, appID int64, name, path string, sizeGB int) error
	Delete(ctx context.Context, appID int64, name string) error
}

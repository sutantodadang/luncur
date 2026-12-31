// Package repositories defines addon persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

// ErrDuplicate signals a UNIQUE constraint collision while creating an addon.
var ErrDuplicate = errors.New("duplicate addon")

// ErrAlreadyAttached signals an addon is already attached to the app.
var ErrAlreadyAttached = errors.New("addon already attached")

// Addon is a project-level Postgres/Redis instance; credentials are sealed
// (same pattern as env_vars) and materialized into a K8s Secret at
// provision time.
type Addon struct {
	ID        int64
	ProjectID int64
	// EnvironmentID is the owning environment's id. 0 on rows written before
	// environments existed (backfillEnvironments re-parents those to the
	// project's production environment).
	EnvironmentID int64
	Type          string
	Name          string
	Version       string
	SizeGB        int
	CredsEnc      []byte
	CreatedAt     string
}

// Repository persists addons and their app attachments.
type Repository interface {
	Create(ctx context.Context, projectID int64, typ, name, version string, sizeGB int, credsEnc []byte) (Addon, error)
	Get(ctx context.Context, projectID int64, name string) (Addon, error)
	List(ctx context.Context, projectID int64) ([]Addon, error)
	All(ctx context.Context) ([]Addon, error)
	ListForApp(ctx context.Context, appID int64) ([]Addon, error)
	ListForEnv(ctx context.Context, envID int64) ([]Addon, error)
	SetEnvironmentID(ctx context.Context, id, envID int64) error
	SetVersion(ctx context.Context, id int64, version string) error
	Delete(ctx context.Context, id int64) error
	Attach(ctx context.Context, addonID, appID int64) error
	Detach(ctx context.Context, addonID, appID int64) error
	AppIDsForAddon(ctx context.Context, addonID int64) ([]int64, error)
}

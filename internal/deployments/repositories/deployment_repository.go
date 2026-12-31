// Package repositories defines deployment persistence contracts.
package repositories

import (
	"context"
	"database/sql"
	"errors"
)

var ErrNotFound = errors.New("not found")

// Deployment records one deploy. ID and RolledBackFrom are opaque ids (see
// store.NewID), not sequential integers — never parse, sort, or compare them
// for ordering. Seq is the per-app human-facing deploy number (#1, #2, ...);
// it's the only deployment number a user ever sees.
type Deployment struct {
	ID             string
	AppID          int64
	Seq            int64
	Status         string
	ImageRef       string
	LogPath        string
	CreatedBy      sql.NullInt64
	CreatedAt      string
	RolledBackFrom string
	// FailReason and ReadyAt come from deployment_outcomes (the rollout
	// gate): why a failed deploy failed, and when a live one became ready.
	FailReason string
	ReadyAt    string
}

// CreateParams is the input to Insert / InsertRollback. CreatedBy 0 is stored
// as NULL (unattributed).
type CreateParams struct {
	ID             string
	AppID          int64
	Status         string
	ImageRef       string
	CreatedBy      int64
	RolledBackFrom string
}

// Repository persists deploy history rows.
type Repository interface {
	Insert(ctx context.Context, p CreateParams) error
	InsertRollback(ctx context.Context, p CreateParams) error
	Get(ctx context.Context, id string) (Deployment, error)
	Latest(ctx context.Context, appID int64) (Deployment, error)
	LatestLive(ctx context.Context, appID int64) (Deployment, error)
	SetStatus(ctx context.Context, id, status string) error
	SetImage(ctx context.Context, id, imageRef string) error
	SetLog(ctx context.Context, id, logPath string) error
	CountByApp(ctx context.Context, appID int64) (int64, error)
	LatestStatusesForProject(ctx context.Context, projectID int64) (map[int64]string, error)
	Stuck(ctx context.Context, olderThanMin int) ([]Deployment, error)
	Unfinished(ctx context.Context) ([]Deployment, error)
	ListByApp(ctx context.Context, appID int64) ([]Deployment, error)
}

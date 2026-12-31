// Package repositories defines job run persistence contracts.
package repositories

import (
	"context"
	"database/sql"
	"errors"
)

var ErrNotFound = errors.New("not found")

// JobRun is one triggered run of a kind=job app. ExitCode is only valid
// once the run has finished, and may stay invalid when the pod's exit code
// could not be determined.
type JobRun struct {
	ID         int64
	AppID      int64
	Status     string // running|succeeded|failed
	Nodes      int
	Framework  string
	ExitCode   sql.NullInt64
	StartedAt  string
	FinishedAt sql.NullString
}

// Repository persists triggered job runs.
type Repository interface {
	Create(ctx context.Context, appID int64, nodes int, framework string) (JobRun, error)
	Get(ctx context.Context, id int64) (JobRun, error)
	Finish(ctx context.Context, id int64, status string, exitCode *int64) error
	List(ctx context.Context, appID int64) ([]JobRun, error)
	Running(ctx context.Context) ([]JobRun, error)
}

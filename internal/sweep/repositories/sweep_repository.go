// Package repositories defines hyperparameter sweep persistence contracts.
package repositories

import (
	"context"
	"database/sql"
	"errors"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrAlreadyFinished = errors.New("already finished")
)

// Sweep is a hyperparameter search over a kind=job app: MaxTrials trial
// configurations are pre-expanded at creation (grid or random, see
// internal/sweep) and driven Parallel-at-a-time by the server's sweep loop.
type Sweep struct {
	ID        string
	AppID     int64
	Metric    string
	Direction string // "min" | "max"
	MaxTrials int
	Parallel  int
	EarlyStop bool
	Nodes     int
	Framework string
	Seed      int64
	Status    string // running|done|stopped|failed
	Warning   string // sticky operator-facing note (e.g. mlflow degraded)
	CreatedBy sql.NullInt64
	CreatedAt string
}

// SweepTrial is one configuration within a Sweep. RunID is set once the
// trial has been launched as a job_runs row.
type SweepTrial struct {
	ID          string
	SweepID     string
	RunID       sql.NullInt64 // job_runs.id once launched
	ParamsJSON  string        // map[string]string
	MetricValue sql.NullFloat64
	MetricStep  sql.NullInt64
	State       string // pending|running|done|failed|pruned
	CreatedAt   string
}

// Repository persists sweeps and their trials.
type Repository interface {
	Create(ctx context.Context, sw Sweep, id string, trialIDs, trialParams []string) (Sweep, []SweepTrial, error)
	Get(ctx context.Context, id string) (Sweep, error)
	List(ctx context.Context, appID int64) ([]Sweep, error)
	Active(ctx context.Context) ([]Sweep, error)
	Finish(ctx context.Context, id, status string) error
	SetWarning(ctx context.Context, id, warning string) error
	ListTrials(ctx context.Context, sweepID string) ([]SweepTrial, error)
	MarkTrialLaunched(ctx context.Context, trialID string, runID int64) error
	FinishTrial(ctx context.Context, trialID, state string, value *float64, step *int64) error
}

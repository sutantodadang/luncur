// Package repositories defines rollout state persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

// Rollout is a canary / blue-green deploy's step-machine state (rollouts).
//
// Phases: starting (canary track rolling out) → stepping (traffic weights)
// → promoting (stable rolled to the new image) → done; or aborted.
// promote-requested / abort-requested are set by the API and acted on by
// the step loop at its next tick.
type Rollout struct {
	DeployID      string `json:"deploy_id"`
	AppID         int64  `json:"-"`
	Strategy      string `json:"strategy"`
	Step          int    `json:"step"`
	Weight        int    `json:"weight"`
	Phase         string `json:"phase"`
	StepStartedAt string `json:"step_started_at"`
	ProbesOK      int    `json:"probes_ok"`
	ProbesTotal   int    `json:"probes_total"`
	Note          string `json:"note,omitempty"`
	UpdatedAt     string `json:"updated_at"`
}

// Repository persists canary / blue-green rollout state.
type Repository interface {
	Create(ctx context.Context, deployID string, appID int64, strategy string) (Rollout, error)
	Get(ctx context.Context, deployID string) (Rollout, error)
	Active(ctx context.Context, appID int64) (Rollout, error)
	SetStep(ctx context.Context, deployID string, step, weight int) error
	SetPhase(ctx context.Context, deployID, phase, note string) error
	RequestPhase(ctx context.Context, deployID, phase string) (bool, error)
	AddProbe(ctx context.Context, deployID string, ok bool) error
}

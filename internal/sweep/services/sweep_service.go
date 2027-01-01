// Package services contains hyperparameter sweep validation and orchestration.
package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/sutantodadang/luncur/internal/sweep/repositories"
)

// ValidationError signals bad caller input so store/HTTP layers can map it to 400.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func validationErrorf(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

type Service struct {
	repo  repositories.Repository
	newID func() string
}

func NewService(repo repositories.Repository, newID func() string) *Service {
	return &Service{repo: repo, newID: newID}
}

// Create validates and inserts a sweep plus one pending trial per trialParams
// entry, generating a fresh id for the sweep and each trial.
func (s *Service) Create(ctx context.Context, sw repositories.Sweep, trialParams []string) (repositories.Sweep, []repositories.SweepTrial, error) {
	if sw.Direction != "min" && sw.Direction != "max" {
		return repositories.Sweep{}, nil, validationErrorf("direction must be min or max, got %q", sw.Direction)
	}
	if sw.MaxTrials < 1 {
		return repositories.Sweep{}, nil, validationErrorf("max_trials must be >= 1, got %d", sw.MaxTrials)
	}
	if sw.Parallel < 1 {
		return repositories.Sweep{}, nil, validationErrorf("parallel must be >= 1, got %d", sw.Parallel)
	}
	if len(trialParams) < 1 {
		return repositories.Sweep{}, nil, validationErrorf("at least one trial is required")
	}
	if sw.Nodes < 1 {
		sw.Nodes = 1
	}
	id := s.newID()
	trialIDs := make([]string, len(trialParams))
	for i := range trialIDs {
		trialIDs[i] = s.newID()
	}
	return s.repo.Create(ctx, sw, id, trialIDs, trialParams)
}

func (s *Service) Get(ctx context.Context, id string) (repositories.Sweep, error) {
	return s.repo.Get(ctx, id)
}

// List returns an app's sweeps, newest first, capped at 50.
func (s *Service) List(ctx context.Context, appID int64) ([]repositories.Sweep, error) {
	return s.repo.List(ctx, appID)
}

// Active returns every sweep with status "running", across all apps.
func (s *Service) Active(ctx context.Context) ([]repositories.Sweep, error) {
	return s.repo.Active(ctx)
}

// Finish marks a sweep done, stopped, or failed.
func (s *Service) Finish(ctx context.Context, id, status string) error {
	if status != "done" && status != "stopped" && status != "failed" {
		return errors.New("finish status must be done, stopped, or failed")
	}
	return s.repo.Finish(ctx, id, status)
}

func (s *Service) SetWarning(ctx context.Context, id, warning string) error {
	return s.repo.SetWarning(ctx, id, warning)
}

func (s *Service) ListTrials(ctx context.Context, sweepID string) ([]repositories.SweepTrial, error) {
	return s.repo.ListTrials(ctx, sweepID)
}

func (s *Service) MarkTrialLaunched(ctx context.Context, trialID string, runID int64) error {
	return s.repo.MarkTrialLaunched(ctx, trialID, runID)
}

// FinishTrial transitions a running trial to done, failed, or pruned.
func (s *Service) FinishTrial(ctx context.Context, trialID, state string, value *float64, step *int64) error {
	if state != "done" && state != "failed" && state != "pruned" {
		return errors.New("finish state must be done, failed, or pruned")
	}
	return s.repo.FinishTrial(ctx, trialID, state, value, step)
}

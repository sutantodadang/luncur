// Package services contains rollout state orchestration.
package services

import (
	"context"

	"github.com/sutantodadang/luncur/internal/rollout/repositories"
)

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

// RolloutActive reports whether a phase still needs the step loop.
func RolloutActive(phase string) bool {
	return phase != "done" && phase != "aborted"
}

// Create starts a deploy's rollout record in phase "starting".
func (s *Service) Create(ctx context.Context, deployID string, appID int64, strategy string) (repositories.Rollout, error) {
	return s.repo.Create(ctx, deployID, appID, strategy)
}

func (s *Service) Get(ctx context.Context, deployID string) (repositories.Rollout, error) {
	return s.repo.Get(ctx, deployID)
}

// Active returns the app's newest rollout still in progress.
func (s *Service) Active(ctx context.Context, appID int64) (repositories.Rollout, error) {
	return s.repo.Active(ctx, appID)
}

// SetStep moves the rollout to step/weight (phase stepping) and resets the
// step's probe tally and clock.
func (s *Service) SetStep(ctx context.Context, deployID string, step, weight int) error {
	return s.repo.SetStep(ctx, deployID, step, weight)
}

// SetPhase sets the phase (and note, when non-empty).
func (s *Service) SetPhase(ctx context.Context, deployID, phase, note string) error {
	return s.repo.SetPhase(ctx, deployID, phase, note)
}

// RequestPhase records a promote/abort request, only while the rollout is
// still running (returns false otherwise).
func (s *Service) RequestPhase(ctx context.Context, deployID, phase string) (bool, error) {
	return s.repo.RequestPhase(ctx, deployID, phase)
}

// AddProbe tallies one canary probe for the current step.
func (s *Service) AddProbe(ctx context.Context, deployID string, ok bool) error {
	return s.repo.AddProbe(ctx, deployID, ok)
}

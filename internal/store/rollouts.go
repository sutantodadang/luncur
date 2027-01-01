package store

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/rollout/repositories"
	"github.com/sutantodadang/luncur/internal/rollout/services"
)

// Rollout is a canary / blue-green deploy's step-machine state (rollouts).
type Rollout = repositories.Rollout

// RolloutActive reports whether a phase still needs the step loop.
func RolloutActive(phase string) bool {
	return services.RolloutActive(phase)
}

func (s *Store) rolloutService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db))
}

// mapRolloutError preserves store's public error contract: missing rows stay
// ErrNotFound.
func mapRolloutError(err error) error {
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// CreateRollout starts a deploy's rollout record in phase "starting".
func (s *Store) CreateRollout(deployID string, appID int64, strategy string) (Rollout, error) {
	r, err := s.rolloutService().Create(context.Background(), deployID, appID, strategy)
	return r, mapRolloutError(err)
}

// GetRollout returns a deploy's rollout record.
func (s *Store) GetRollout(deployID string) (Rollout, error) {
	r, err := s.rolloutService().Get(context.Background(), deployID)
	return r, mapRolloutError(err)
}

// ActiveRollout returns the app's newest rollout still in progress.
func (s *Store) ActiveRollout(appID int64) (Rollout, error) {
	r, err := s.rolloutService().Active(context.Background(), appID)
	return r, mapRolloutError(err)
}

// SetRolloutStep moves the rollout to step/weight (phase stepping) and
// resets the step's probe tally and clock.
func (s *Store) SetRolloutStep(deployID string, step, weight int) error {
	return mapRolloutError(s.rolloutService().SetStep(context.Background(), deployID, step, weight))
}

// SetRolloutPhase sets the phase (and note, when non-empty).
func (s *Store) SetRolloutPhase(deployID, phase, note string) error {
	return mapRolloutError(s.rolloutService().SetPhase(context.Background(), deployID, phase, note))
}

// RequestRolloutPhase records a promote/abort request, only while the
// rollout is still running (returns false otherwise).
func (s *Store) RequestRolloutPhase(deployID, phase string) (bool, error) {
	ok, err := s.rolloutService().RequestPhase(context.Background(), deployID, phase)
	return ok, mapRolloutError(err)
}

// AddRolloutProbe tallies one canary probe for the current step.
func (s *Store) AddRolloutProbe(deployID string, ok bool) error {
	return mapRolloutError(s.rolloutService().AddProbe(context.Background(), deployID, ok))
}

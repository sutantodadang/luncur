package store

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/sweep/repositories"
	"github.com/sutantodadang/luncur/internal/sweep/services"
)

// Sweep is a hyperparameter search over a kind=job app. See
// internal/sweep/repositories.Sweep for the persistence shape.
type Sweep = repositories.Sweep

// SweepTrial is one configuration within a Sweep.
type SweepTrial = repositories.SweepTrial

func (s *Store) sweepService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db), NewID)
}

// mapSweepError preserves store's public error contract: caller-input
// rejections stay *ValidationError, missing rows stay ErrNotFound, and a
// terminal sweep stays ErrAlreadyFinished.
func mapSweepError(err error) error {
	if err == nil {
		return nil
	}
	var ve *services.ValidationError
	if errors.As(err, &ve) {
		return validationErrorf("%s", ve.Message)
	}
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	if errors.Is(err, repositories.ErrAlreadyFinished) {
		return ErrAlreadyFinished
	}
	return err
}

// CreateSweep inserts a sweep (status "running") plus one pending trial per
// entry in trialParams, in a single transaction. trialParams entries are
// opaque JSON strings (map[string]string) produced by internal/sweep.Expand.
func (s *Store) CreateSweep(sw Sweep, trialParams []string) (Sweep, []SweepTrial, error) {
	got, trials, err := s.sweepService().Create(context.Background(), sw, trialParams)
	return got, trials, mapSweepError(err)
}

func (s *Store) GetSweep(id string) (Sweep, error) {
	sw, err := s.sweepService().Get(context.Background(), id)
	return sw, mapSweepError(err)
}

// ListSweeps returns an app's sweeps, newest first, capped at 50.
func (s *Store) ListSweeps(appID int64) ([]Sweep, error) {
	list, err := s.sweepService().List(context.Background(), appID)
	return list, mapSweepError(err)
}

// ActiveSweeps returns every sweep with status "running", across all apps —
// the set the server's sweep loop drives each tick.
func (s *Store) ActiveSweeps() ([]Sweep, error) {
	list, err := s.sweepService().Active(context.Background())
	return list, mapSweepError(err)
}

// FinishSweep marks a sweep done, stopped, or failed.
func (s *Store) FinishSweep(id, status string) error {
	return mapSweepError(s.sweepService().Finish(context.Background(), id, status))
}

// SetSweepWarning sets a sticky operator-facing note on the sweep (e.g. an
// mlflow degradation).
func (s *Store) SetSweepWarning(id, warning string) error {
	return mapSweepError(s.sweepService().SetWarning(context.Background(), id, warning))
}

// ListTrials returns a sweep's trials, oldest first (insertion order).
func (s *Store) ListTrials(sweepID string) ([]SweepTrial, error) {
	list, err := s.sweepService().ListTrials(context.Background(), sweepID)
	return list, mapSweepError(err)
}

// MarkTrialLaunched transitions a trial pending -> running once its job_runs
// row exists.
func (s *Store) MarkTrialLaunched(trialID string, runID int64) error {
	return mapSweepError(s.sweepService().MarkTrialLaunched(context.Background(), trialID, runID))
}

// FinishTrial transitions a running trial to done, failed, or pruned.
func (s *Store) FinishTrial(trialID, state string, value *float64, step *int64) error {
	return mapSweepError(s.sweepService().FinishTrial(context.Background(), trialID, state, value, step))
}

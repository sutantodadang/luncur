package store

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/jobrun/repositories"
	"github.com/sutantodadang/luncur/internal/jobrun/services"
)

// JobRun is one triggered run of a kind=job app.
type JobRun = repositories.JobRun

func (s *Store) jobRunService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db))
}

// mapJobRunError preserves store's public error contract: missing rows stay
// ErrNotFound.
func mapJobRunError(err error) error {
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// CreateJobRun records the start of a run (status "running") with the node
// count and framework preset the run actually uses.
func (s *Store) CreateJobRun(appID int64, nodes int, framework string) (JobRun, error) {
	r, err := s.jobRunService().Create(context.Background(), appID, nodes, framework)
	return r, mapJobRunError(err)
}

func (s *Store) GetJobRun(id int64) (JobRun, error) {
	r, err := s.jobRunService().Get(context.Background(), id)
	return r, mapJobRunError(err)
}

// FinishJobRun marks a run finished. exitCode may be nil (unknown).
func (s *Store) FinishJobRun(id int64, status string, exitCode *int64) error {
	return mapJobRunError(s.jobRunService().Finish(context.Background(), id, status, exitCode))
}

// ListJobRuns returns an app's runs, newest first, capped at 50.
func (s *Store) ListJobRuns(appID int64) ([]JobRun, error) {
	list, err := s.jobRunService().List(context.Background(), appID)
	return list, mapJobRunError(err)
}

// RunningJobRuns returns every run still marked running, oldest first — the
// set a server restart must re-attach watchers to (see
// server.resumeRunWatchers).
func (s *Store) RunningJobRuns() ([]JobRun, error) {
	list, err := s.jobRunService().Running(context.Background())
	return list, mapJobRunError(err)
}

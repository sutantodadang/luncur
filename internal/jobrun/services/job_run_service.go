// Package services contains job run lifecycle orchestration.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/jobrun/repositories"
)

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

// Create records the start of a run (status "running") with the node count
// and framework preset the run actually uses. Nodes below 1 default to 1.
func (s *Service) Create(ctx context.Context, appID int64, nodes int, framework string) (repositories.JobRun, error) {
	if nodes < 1 {
		nodes = 1
	}
	return s.repo.Create(ctx, appID, nodes, framework)
}

func (s *Service) Get(ctx context.Context, id int64) (repositories.JobRun, error) {
	return s.repo.Get(ctx, id)
}

// Finish marks a run finished. exitCode may be nil (unknown).
func (s *Service) Finish(ctx context.Context, id int64, status string, exitCode *int64) error {
	if status != "succeeded" && status != "failed" {
		return errors.New("finish status must be succeeded or failed")
	}
	return s.repo.Finish(ctx, id, status, exitCode)
}

// List returns an app's runs, newest first, capped at 50.
func (s *Service) List(ctx context.Context, appID int64) ([]repositories.JobRun, error) {
	return s.repo.List(ctx, appID)
}

// Running returns every run still marked running, oldest first.
func (s *Service) Running(ctx context.Context) ([]repositories.JobRun, error) {
	return s.repo.Running(ctx)
}

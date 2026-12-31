// Package services contains cron app control policy.
package services

import (
	"context"
	"errors"
	"time"

	"github.com/sutantodadang/luncur/internal/cron/repositories"
)

var (
	ErrKubeUnavailable = repositories.ErrKubeUnavailable
	ErrNotDeployed     = errors.New("app has no live deployment; deploy an image first")
)

type CronService interface {
	SetSuspended(ctx context.Context, app repositories.App, suspend bool) error
	Trigger(ctx context.Context, app repositories.App) (string, error)
	Runs(ctx context.Context, app repositories.App) ([]repositories.Run, error)
}

type ControlService struct {
	repository repositories.CronRepository
	sync       func(ctx context.Context, app repositories.App, suspend bool) error
	now        func() time.Time
}

func NewControlService(repository repositories.CronRepository, sync func(ctx context.Context, app repositories.App, suspend bool) error) *ControlService {
	return &ControlService{repository: repository, sync: sync, now: time.Now}
}

func (s *ControlService) SetSuspended(ctx context.Context, app repositories.App, suspend bool) error {
	if err := s.repository.SetSuspended(ctx, app.ID, suspend); err != nil {
		return err
	}
	if s.sync != nil {
		app.Suspended = suspend
		return s.sync(ctx, app, suspend)
	}
	return nil
}

func (s *ControlService) Trigger(ctx context.Context, app repositories.App) (string, error) {
	live, err := s.repository.LatestDeploymentLive(ctx, app.ID)
	if err != nil {
		return "", err
	}
	if !live {
		return "", ErrNotDeployed
	}
	return s.repository.TriggerCronJob(ctx, app.Namespace, app.Name, s.now().Unix())
}

func (s *ControlService) Runs(ctx context.Context, app repositories.App) ([]repositories.Run, error) {
	return s.repository.CronRuns(ctx, app.Namespace, app.Name)
}

// Package services contains app health check configuration policy.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/health/repositories"
)

var (
	ErrAppEjected   = errors.New("app is ejected from luncur management")
	ErrKindMismatch = errors.New("health checks are only supported for web apps")
)

type App struct {
	ID         int64
	Kind       string
	Ejected    bool
	HealthPath string
}

type HealthService interface {
	SetHealth(ctx context.Context, app App, path string, sync func(context.Context, App) error) error
}

type HealthManagementService struct {
	repository repositories.HealthRepository
}

func NewHealthManagementService(repository repositories.HealthRepository) *HealthManagementService {
	return &HealthManagementService{repository: repository}
}

// SetHealth validates, persists and then opportunistically re-applies a live app.
func (s *HealthManagementService) SetHealth(ctx context.Context, app App, path string, sync func(context.Context, App) error) error {
	if app.Ejected {
		return ErrAppEjected
	}
	if app.Kind != "web" {
		return ErrKindMismatch
	}
	if err := s.repository.SetHealthPath(ctx, app.ID, path); err != nil {
		return err
	}
	app.HealthPath = path
	if sync != nil {
		return sync(ctx, app)
	}
	return nil
}

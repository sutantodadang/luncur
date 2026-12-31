// Package services contains addon restore validation and execution policy.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/addonrestore/repositories"
	backupservices "github.com/sutantodadang/luncur/internal/backup/services"
)

var (
	ErrNotFound        = repositories.ErrNotFound
	ErrExecUnavailable = errors.New("kubernetes exec is not available")
	ErrUnsupported     = backupservices.ErrRestoreUnsupported
)

type Dependencies struct {
	Repository    repositories.Repository
	ExecAvailable func() bool
	Restore       func(ctx context.Context, addon repositories.Addon, dump []byte) error
}

type Service interface {
	Prepare(ctx context.Context, projectID int64, name string) (repositories.Addon, error)
	Restore(ctx context.Context, addon repositories.Addon, dump []byte) error
}

type RestoreService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *RestoreService {
	return &RestoreService{deps: deps}
}

func (s *RestoreService) Prepare(ctx context.Context, projectID int64, name string) (repositories.Addon, error) {
	a, err := s.deps.Repository.GetAddon(ctx, projectID, name)
	if err != nil {
		return repositories.Addon{}, err
	}
	if s.deps.ExecAvailable == nil || !s.deps.ExecAvailable() {
		return repositories.Addon{}, ErrExecUnavailable
	}
	if a.Type != "postgres" && a.Type != "redis" {
		return repositories.Addon{}, ErrUnsupported
	}
	return a, nil
}

func (s *RestoreService) Restore(ctx context.Context, addon repositories.Addon, dump []byte) error {
	return s.deps.Restore(ctx, addon, dump)
}

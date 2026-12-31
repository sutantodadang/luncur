// Package services contains git token set/clear policy and sealing.
package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/sutantodadang/luncur/internal/gittoken/repositories"
	"github.com/sutantodadang/luncur/internal/secret"
)

var (
	ErrAppEjected        = errors.New("app is ejected from luncur management")
	ErrGitTokenNeedsGit  = errors.New("git token requires a git-source app")
	ErrSealerUnavailable = secret.ErrSealerUnavailable
)

type App struct {
	ID         int64
	SourceType string
	Ejected    bool
}

type Service interface {
	Set(ctx context.Context, app App, token string) error
	Clear(ctx context.Context, app App) error
}

type ManagementService struct {
	repository repositories.GitTokenRepository
	sealer     repositories.Sealer
}

func NewService(repository repositories.GitTokenRepository, sealer repositories.Sealer) *ManagementService {
	return &ManagementService{repository: repository, sealer: sealer}
}

// Set seals token and stores it. The token is used only to clone a private
// repo at build time; it is not synced to any live workload.
func (s *ManagementService) Set(ctx context.Context, app App, token string) error {
	if app.Ejected {
		return ErrAppEjected
	}
	if app.SourceType != "git" {
		return ErrGitTokenNeedsGit
	}
	if s.sealer == nil {
		return ErrSealerUnavailable
	}
	sealed, err := s.sealer.Seal([]byte(token))
	if err != nil {
		if errors.Is(err, ErrSealerUnavailable) {
			return ErrSealerUnavailable
		}
		return fmt.Errorf("seal git token: %w", err)
	}
	return s.repository.SetGitToken(ctx, app.ID, sealed)
}

// Clear removes an app's stored git token.
func (s *ManagementService) Clear(ctx context.Context, app App) error {
	if app.Ejected {
		return ErrAppEjected
	}
	return s.repository.SetGitToken(ctx, app.ID, nil)
}

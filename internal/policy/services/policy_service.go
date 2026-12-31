// Package services contains app rollout policy and deploy outcome operations.
package services

import (
	"context"
	"errors"
	"time"

	"github.com/sutantodadang/luncur/internal/policy/repositories"
)

type Service struct {
	repository repositories.Repository
}

func NewService(repository repositories.Repository) *Service {
	return &Service{repository: repository}
}

// GetAppPolicy returns the app's policy, or the defaults when it has none stored.
func (s *Service) GetAppPolicy(ctx context.Context, appID int64) (repositories.AppPolicy, error) {
	p, err := s.repository.GetAppPolicy(ctx, appID)
	if errors.Is(err, repositories.ErrNotFound) {
		return repositories.DefaultAppPolicy(appID), nil
	}
	return p, err
}

// SetAppPolicy validates and upserts the app's policy.
func (s *Service) SetAppPolicy(ctx context.Context, p repositories.AppPolicy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return s.repository.SaveAppPolicy(ctx, p)
}

func (s *Service) CopyAppPolicy(ctx context.Context, fromAppID, toAppID int64) error {
	return s.repository.CopyAppPolicy(ctx, fromAppID, toAppID)
}

func (s *Service) GetDeployOutcome(ctx context.Context, deployID string) (repositories.DeployOutcome, error) {
	return s.repository.GetDeployOutcome(ctx, deployID)
}

func (s *Service) SetDeployProgress(ctx context.Context, deployID string, ready, want int) error {
	return s.repository.SetDeployProgress(ctx, deployID, ready, want)
}

func (s *Service) SetDeployFailReason(ctx context.Context, deployID, reason string) error {
	return s.repository.SetDeployFailReason(ctx, deployID, reason)
}

func (s *Service) SetDeployReady(ctx context.Context, deployID string, at time.Time) error {
	return s.repository.SetDeployReady(ctx, deployID, at)
}

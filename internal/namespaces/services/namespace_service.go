// Package services resolves the Kubernetes namespace and environment for apps
// and addons.
package services

import (
	"context"

	"github.com/sutantodadang/luncur/internal/namespaces/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

// AddonNamespace resolves the Kubernetes namespace an addon's pod runs in.
func (s *Service) AddonNamespace(ctx context.Context, ad store.Addon) (string, error) {
	if ad.EnvironmentID != 0 {
		env, err := s.repo.GetEnvironmentByID(ctx, ad.EnvironmentID)
		if err != nil {
			return "", err
		}
		return env.Namespace, nil
	}
	p, err := s.repo.GetProjectByID(ctx, ad.ProjectID)
	if err != nil {
		return "", err
	}
	return p.Namespace, nil
}

// AppNamespace resolves the Kubernetes namespace an app's objects live in.
func (s *Service) AppNamespace(ctx context.Context, a store.App) (string, error) {
	if a.EnvironmentID != 0 {
		env, err := s.repo.GetEnvironmentByID(ctx, a.EnvironmentID)
		if err != nil {
			return "", err
		}
		return env.Namespace, nil
	}
	p, err := s.repo.GetProjectByID(ctx, a.ProjectID)
	if err != nil {
		return "", err
	}
	return p.Namespace, nil
}

// AppEnvironment resolves the environment an app lives in.
func (s *Service) AppEnvironment(ctx context.Context, a store.App) (store.Environment, error) {
	if a.EnvironmentID != 0 {
		return s.repo.GetEnvironmentByID(ctx, a.EnvironmentID)
	}
	p, err := s.repo.GetProjectByID(ctx, a.ProjectID)
	if err != nil {
		return store.Environment{}, err
	}
	return store.Environment{ProjectID: p.ID, Namespace: p.Namespace}, nil
}

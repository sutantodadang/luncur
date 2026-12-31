// Package services contains redeploy policy, gates and error sentinels.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/redeploy/repositories"
)

var (
	ErrNoDeployYet      = errors.New("app has not been deployed yet")
	ErrAppEjected       = errors.New("app is ejected from luncur management")
	ErrKubeUnavailable  = errors.New("kubernetes is not configured")
	ErrBuildUnavailable = errors.New("server has no data directory configured")
)

type Dependencies struct {
	Repository repositories.Repository
	DeployGit  func(p repositories.Project, env repositories.Environment, a repositories.App, userID int64) (repositories.Deployment, error)
	ApplyImage func(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, d repositories.Deployment, image string) error
}

type Service interface {
	Redeploy(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, userID int64) (repositories.Deployment, error)
}

type RedeployService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *RedeployService {
	return &RedeployService{deps: deps}
}

// Redeploy re-rolls an app's current release: a git app rebuilds from its
// repo; any other app re-applies its latest image as a new deployment.
func (s *RedeployService) Redeploy(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, userID int64) (repositories.Deployment, error) {
	if a.Ejected {
		return repositories.Deployment{}, ErrAppEjected
	}
	if a.SourceType == "git" {
		return s.deps.DeployGit(p, env, a, userID)
	}
	latest, err := s.deps.Repository.LatestDeployment(ctx, a.ID)
	if errors.Is(err, repositories.ErrNotFound) {
		return repositories.Deployment{}, ErrNoDeployYet
	}
	if err != nil {
		return repositories.Deployment{}, err
	}
	if latest.ImageRef == "" {
		return repositories.Deployment{}, ErrNoDeployYet
	}
	d, err := s.deps.Repository.CreateDeployment(ctx, a.ID, "deploying", latest.ImageRef, userID)
	if err != nil {
		return repositories.Deployment{}, err
	}
	if err := s.deps.ApplyImage(ctx, p, env, a, d, latest.ImageRef); err != nil {
		return repositories.Deployment{}, err
	}
	return d, nil
}

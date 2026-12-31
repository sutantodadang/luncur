// Package services contains rollback target selection, registry check and apply policy.
package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/sutantodadang/luncur/internal/rollback/repositories"
)

var (
	ErrNoRollbackTarget = errors.New("no previous live deployment to roll back to")
	ErrAppEjected       = errors.New("app is ejected from luncur management")
	ErrNotFound         = repositories.ErrNotFound
)

type ImageMissingError struct{ Ref string }

func (e *ImageMissingError) Error() string {
	return fmt.Sprintf("image %s is no longer in the registry", e.Ref)
}

type RegistryCheckError struct{ Err error }

func (e *RegistryCheckError) Error() string { return e.Err.Error() }
func (e *RegistryCheckError) Unwrap() error { return e.Err }

type Dependencies struct {
	Repository   repositories.Repository
	RegistryHost string
	Apply        func(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, d repositories.Deployment, image string) error
	HTTPClient   *http.Client
}

type Service interface {
	Rollback(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, userID int64, deployID string) (repositories.Deployment, error)
}

type RollbackService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *RollbackService {
	if deps.HTTPClient == nil {
		deps.HTTPClient = http.DefaultClient
	}
	return &RollbackService{deps: deps}
}

func (s *RollbackService) target(ctx context.Context, a repositories.App, deployID string) (repositories.Deployment, error) {
	if deployID != "" {
		d, err := s.deps.Repository.GetDeployment(ctx, deployID)
		if err != nil || d.AppID != a.ID {
			return repositories.Deployment{}, ErrNotFound
		}
		if d.ImageRef == "" {
			return repositories.Deployment{}, ErrNoRollbackTarget
		}
		return d, nil
	}
	latest, err := s.deps.Repository.LatestDeployment(ctx, a.ID)
	if err != nil {
		return repositories.Deployment{}, ErrNoRollbackTarget
	}
	history, err := s.deps.Repository.ListDeployments(ctx, a.ID)
	if err != nil {
		return repositories.Deployment{}, err
	}
	for _, d := range history {
		if d.ID != latest.ID && d.Status == "live" && d.ImageRef != "" {
			return d, nil
		}
	}
	return repositories.Deployment{}, ErrNoRollbackTarget
}

func (s *RollbackService) imageInRegistry(ctx context.Context, ref string) (bool, error) {
	rest, ok := strings.CutPrefix(ref, s.deps.RegistryHost+"/")
	if !ok {
		return true, nil
	}
	name, tag, ok := strings.Cut(rest, ":")
	if !ok {
		return true, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead,
		"http://"+s.deps.RegistryHost+"/v2/"+name+"/manifests/"+tag, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept",
		"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json")
	resp, err := s.deps.HTTPClient.Do(req)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK, nil
}

func (s *RollbackService) Rollback(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, userID int64, deployID string) (repositories.Deployment, error) {
	if a.Ejected {
		return repositories.Deployment{}, ErrAppEjected
	}
	target, err := s.target(ctx, a, deployID)
	if err != nil {
		return repositories.Deployment{}, err
	}
	present, err := s.imageInRegistry(ctx, target.ImageRef)
	if err != nil {
		return repositories.Deployment{}, &RegistryCheckError{Err: err}
	}
	if !present {
		return repositories.Deployment{}, &ImageMissingError{Ref: target.ImageRef}
	}
	d, err := s.deps.Repository.CreateRollbackDeployment(ctx, a.ID, target.ImageRef, userID, target.ID)
	if err != nil {
		return repositories.Deployment{}, err
	}
	if err := s.deps.Apply(ctx, p, env, a, d, target.ImageRef); err != nil {
		return repositories.Deployment{}, err
	}
	if cur, err := s.deps.Repository.GetDeployment(ctx, d.ID); err == nil {
		d.Status = cur.Status
	}
	return d, nil
}

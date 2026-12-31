// Package services contains addon validation and orchestration.
package services

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/sutantodadang/luncur/internal/addon/repositories"
)

// nameRe enforces the same DNS-1123 label rule as store.validName; addon
// names embed in Kubernetes object names.
var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) CreateAddon(ctx context.Context, projectID int64, typ, name, version string, sizeGB int, credsEnc []byte) (repositories.Addon, error) {
	switch typ {
	case "postgres", "redis", "minio", "mlflow":
	default:
		return repositories.Addon{}, fmt.Errorf("unsupported addon type %q (postgres|redis|minio|mlflow)", typ)
	}
	if !nameRe.MatchString(name) {
		return repositories.Addon{}, fmt.Errorf("invalid addon name %q (lowercase letters, digits, dashes; max 40 chars)", name)
	}
	if sizeGB < 1 {
		sizeGB = 1
	}
	a, err := s.repo.Create(ctx, projectID, typ, name, version, sizeGB, credsEnc)
	if errors.Is(err, repositories.ErrDuplicate) {
		return repositories.Addon{}, fmt.Errorf("addon %q already exists in this project", name)
	}
	return a, err
}

func (s *Service) GetAddon(ctx context.Context, projectID int64, name string) (repositories.Addon, error) {
	return s.repo.Get(ctx, projectID, name)
}

func (s *Service) ListAddons(ctx context.Context, projectID int64) ([]repositories.Addon, error) {
	return s.repo.List(ctx, projectID)
}

func (s *Service) AllAddons(ctx context.Context) ([]repositories.Addon, error) {
	return s.repo.All(ctx)
}

func (s *Service) AddonsForApp(ctx context.Context, appID int64) ([]repositories.Addon, error) {
	return s.repo.ListForApp(ctx, appID)
}

func (s *Service) AddonsForEnv(ctx context.Context, envID int64) ([]repositories.Addon, error) {
	return s.repo.ListForEnv(ctx, envID)
}

func (s *Service) SetAddonEnvironmentID(ctx context.Context, id, envID int64) error {
	return s.repo.SetEnvironmentID(ctx, id, envID)
}

func (s *Service) SetAddonVersion(ctx context.Context, id int64, version string) error {
	return s.repo.SetVersion(ctx, id, version)
}

func (s *Service) DeleteAddon(ctx context.Context, id int64) error {
	return s.repo.Delete(ctx, id)
}

func (s *Service) AttachAddon(ctx context.Context, addonID, appID int64) error {
	err := s.repo.Attach(ctx, addonID, appID)
	if errors.Is(err, repositories.ErrAlreadyAttached) {
		return errors.New("addon is already attached to this app")
	}
	return err
}

func (s *Service) DetachAddon(ctx context.Context, addonID, appID int64) error {
	return s.repo.Detach(ctx, addonID, appID)
}

func (s *Service) AppIDsForAddon(ctx context.Context, addonID int64) ([]int64, error) {
	return s.repo.AppIDsForAddon(ctx, addonID)
}

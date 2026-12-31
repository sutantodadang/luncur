// Package services contains volume validation and orchestration.
package services

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/sutantodadang/luncur/internal/volume/repositories"
)

// ValidationError signals bad caller input so HTTP handlers can map it to a 400.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func validationErrorf(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// nameRe enforces a DNS-1123 label (1-40 chars), matching store's app/project
// naming rule so volume names can become Kubernetes object names unmodified.
var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

// validVolumePath enforces an absolute, printable path within a sane length
// so it can become a container mountPath unmodified.
func validVolumePath(p string) error {
	if !strings.HasPrefix(p, "/") {
		return validationErrorf("volume path must be absolute (start with '/'), got %q", p)
	}
	if len(p) > 256 {
		return validationErrorf("volume path must be at most 256 characters, got %d", len(p))
	}
	for _, r := range p {
		if r <= ' ' || r == 0x7f {
			return validationErrorf("volume path must not contain whitespace or control characters")
		}
	}
	return nil
}

func validateSizeGB(sizeGB int) error {
	if sizeGB < 1 || sizeGB > 1000 {
		return validationErrorf("volume size must be 1-1000 GB, got %d", sizeGB)
	}
	return nil
}

// Add registers a new volume for appID. An empty name defaults to the
// last path segment of volPath. Returns a *ValidationError for bad input or
// a name/path collision with an existing volume on the same app.
func (s *Service) Add(ctx context.Context, appID int64, name, volPath string, sizeGB int) (repositories.Volume, error) {
	if err := validVolumePath(volPath); err != nil {
		return repositories.Volume{}, err
	}
	if name == "" {
		name = path.Base(volPath)
	}
	if !nameRe.MatchString(name) {
		return repositories.Volume{}, validationErrorf("invalid volume name %q (lowercase letters, digits, dashes; max 40 chars)", name)
	}
	if err := validateSizeGB(sizeGB); err != nil {
		return repositories.Volume{}, err
	}

	existing, err := s.repo.ListByApp(ctx, appID)
	if err != nil {
		return repositories.Volume{}, fmt.Errorf("list volumes: %w", err)
	}
	for _, v := range existing {
		if v.Name == name {
			return repositories.Volume{}, validationErrorf("volume name %q is already in use", name)
		}
		if v.Path == volPath {
			return repositories.Volume{}, validationErrorf("volume path %q is already in use", volPath)
		}
	}

	id, err := s.repo.Insert(ctx, appID, name, volPath, sizeGB)
	if err != nil {
		return repositories.Volume{}, fmt.Errorf("insert volume: %w", err)
	}
	return repositories.Volume{ID: id, AppID: appID, Name: name, Path: volPath, SizeGB: sizeGB}, nil
}

// Update edits an existing volume's path and size in place, keeping its id
// and name (and therefore its PVC). It enforces the same path, size and
// path-collision rules as Add.
func (s *Service) Update(ctx context.Context, appID int64, name, volPath string, sizeGB int) (repositories.Volume, error) {
	if err := validVolumePath(volPath); err != nil {
		return repositories.Volume{}, err
	}
	if err := validateSizeGB(sizeGB); err != nil {
		return repositories.Volume{}, err
	}
	existing, err := s.repo.ListByApp(ctx, appID)
	if err != nil {
		return repositories.Volume{}, fmt.Errorf("list volumes: %w", err)
	}
	var found *repositories.Volume
	for _, v := range existing {
		if v.Name == name {
			v := v
			found = &v
			break
		}
	}
	if found == nil {
		return repositories.Volume{}, repositories.ErrNotFound
	}
	for _, v := range existing {
		if v.Name != name && v.Path == volPath {
			return repositories.Volume{}, validationErrorf("volume path %q is already in use", volPath)
		}
	}
	if err := s.repo.Update(ctx, appID, name, volPath, sizeGB); err != nil {
		return repositories.Volume{}, fmt.Errorf("update volume: %w", err)
	}
	found.Path, found.SizeGB = volPath, sizeGB
	return *found, nil
}

// List returns appID's volumes ordered by name.
func (s *Service) List(ctx context.Context, appID int64) ([]repositories.Volume, error) {
	return s.repo.ListByApp(ctx, appID)
}

// Delete removes appID's volume named name. ErrNotFound when absent.
func (s *Service) Delete(ctx context.Context, appID int64, name string) error {
	return s.repo.Delete(ctx, appID, name)
}

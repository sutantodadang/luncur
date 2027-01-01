// Package services contains self-update image resolution policy.
package services

import (
	"context"
	"errors"
	"regexp"

	"github.com/sutantodadang/luncur/internal/selfupdate/repositories"
)

var (
	ErrInvalidRequest  = errors.New("version must look like a release tag (e.g. v0.4.2), or pass image explicitly")
	ErrKubeUnavailable = errors.New("kubernetes is not configured")
)

const serverImageRepo = "ghcr.io/sutantodadang/luncur"

var validVersionTag = regexp.MustCompile(`^v[0-9][0-9A-Za-z._-]*$`)

type UpdateService interface {
	UpdateServerImage(ctx context.Context, version, image string) (string, error)
}

type SelfUpdateService struct {
	updater   repositories.ImageUpdater
	namespace string
}

func NewSelfUpdateService(updater repositories.ImageUpdater, namespace string) *SelfUpdateService {
	return &SelfUpdateService{updater: updater, namespace: namespace}
}

func (s *SelfUpdateService) UpdateServerImage(ctx context.Context, version, image string) (string, error) {
	if image == "" {
		if !validVersionTag.MatchString(version) {
			return "", ErrInvalidRequest
		}
		image = serverImageRepo + ":" + version
	}
	if s.updater == nil {
		return "", ErrKubeUnavailable
	}
	if err := s.updater.SetDeploymentImage(ctx, s.namespace, "luncur", "luncur", image); err != nil {
		return "", err
	}
	return image, nil
}

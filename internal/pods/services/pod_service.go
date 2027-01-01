// Package services contains app pod query policy.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/pods/repositories"
)

var ErrKubeUnavailable = errors.New("kubernetes is not configured")

type PodService interface {
	AppPods(ctx context.Context, namespace, app string) ([]repositories.PodInfo, error)
}

type PodQueryService struct {
	repository repositories.PodRepository
}

func NewPodQueryService(repository repositories.PodRepository) *PodQueryService {
	return &PodQueryService{repository: repository}
}

func (s *PodQueryService) AppPods(ctx context.Context, namespace, app string) ([]repositories.PodInfo, error) {
	if s.repository == nil {
		return nil, ErrKubeUnavailable
	}
	return s.repository.AppPodInfos(ctx, namespace, app)
}

// Package services contains GPU instance lifecycle orchestration.
package services

import (
	"context"

	"github.com/sutantodadang/luncur/internal/gpuinstance/repositories"
)

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

// Create records a rent that was just accepted by the provider as active.
func (s *Service) Create(ctx context.Context, provider, externalRef, label, gpuName string, numGPUs int) (repositories.GPUInstance, error) {
	return s.CreateWithStatus(ctx, provider, externalRef, label, gpuName, numGPUs, "active")
}

// CreateWithStatus is Create with an explicit initial status (used for
// ambiguous rents recorded as "renting").
func (s *Service) CreateWithStatus(ctx context.Context, provider, externalRef, label, gpuName string, numGPUs int, status string) (repositories.GPUInstance, error) {
	return s.repo.Create(ctx, provider, externalRef, label, gpuName, numGPUs, status)
}

func (s *Service) Get(ctx context.Context, id int64) (repositories.GPUInstance, error) {
	return s.repo.Get(ctx, id)
}

// List returns every non-destroyed instance, newest first.
func (s *Service) List(ctx context.Context) ([]repositories.GPUInstance, error) {
	return s.repo.List(ctx)
}

// MarkDestroyed flips a row to destroyed after the provider confirmed the
// delete.
func (s *Service) MarkDestroyed(ctx context.Context, id int64) error {
	return s.repo.MarkDestroyed(ctx, id)
}

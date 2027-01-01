package store

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/gpuinstance/repositories"
	"github.com/sutantodadang/luncur/internal/gpuinstance/services"
)

// GPUInstance tracks one rented GPU cloud VM so luncur can stop billing on
// idle and show provenance in the panel.
type GPUInstance = repositories.GPUInstance

type rowScanner interface{ Scan(dest ...any) error }

func (s *Store) gpuInstanceService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db))
}

// mapGPUInstanceError preserves store's public error contract: missing rows
// stay ErrNotFound.
func mapGPUInstanceError(err error) error {
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// CreateGPUInstance records a rent that was just accepted by the provider.
func (s *Store) CreateGPUInstance(provider string, externalRef string, label, gpuName string, numGPUs int) (GPUInstance, error) {
	g, err := s.gpuInstanceService().Create(context.Background(), provider, externalRef, label, gpuName, numGPUs)
	return g, mapGPUInstanceError(err)
}

// CreateGPUInstanceWithStatus is CreateGPUInstance with an explicit initial
// status (used for ambiguous rents recorded as "renting").
func (s *Store) CreateGPUInstanceWithStatus(provider, externalRef, label, gpuName string, numGPUs int, status string) (GPUInstance, error) {
	g, err := s.gpuInstanceService().CreateWithStatus(context.Background(), provider, externalRef, label, gpuName, numGPUs, status)
	return g, mapGPUInstanceError(err)
}

// GetGPUInstance fetches one row by luncur id.
func (s *Store) GetGPUInstance(id int64) (GPUInstance, error) {
	g, err := s.gpuInstanceService().Get(context.Background(), id)
	return g, mapGPUInstanceError(err)
}

// ListGPUInstances returns every non-destroyed instance, newest first.
func (s *Store) ListGPUInstances() ([]GPUInstance, error) {
	list, err := s.gpuInstanceService().List(context.Background())
	return list, mapGPUInstanceError(err)
}

// MarkGPUInstanceDestroyed flips a row to destroyed after the provider
// confirmed the delete.
func (s *Store) MarkGPUInstanceDestroyed(id int64) error {
	return mapGPUInstanceError(s.gpuInstanceService().MarkDestroyed(context.Background(), id))
}

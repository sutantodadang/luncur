package store

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/volume/repositories"
	"github.com/sutantodadang/luncur/internal/volume/services"
)

// Volume is a per-app persistent volume: a single RWO PersistentVolumeClaim
// mounted into the app's Deployment at Path. Only web/worker apps support
// volumes - the render/server layers enforce that gate; this file only
// enforces the shape of a single row.
type Volume = repositories.Volume

func (s *Store) volumeService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db))
}

// mapVolumeError preserves store's public error contract: caller-input
// rejections stay *ValidationError and missing rows stay ErrNotFound.
func mapVolumeError(err error) error {
	if err == nil {
		return nil
	}
	var ve *services.ValidationError
	if errors.As(err, &ve) {
		return validationErrorf("%s", ve.Message)
	}
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// AddVolume registers a new volume for appID. An empty name defaults to the
// last path segment of volPath. Returns a *ValidationError for bad input or
// a name/path collision with an existing volume on the same app.
func (s *Store) AddVolume(appID int64, name, volPath string, sizeGB int) (Volume, error) {
	v, err := s.volumeService().Add(context.Background(), appID, name, volPath, sizeGB)
	return v, mapVolumeError(err)
}

// UpdateVolume edits an existing volume's path and size in place, keeping
// its id and name (and therefore its PVC). It enforces the same path, size
// and path-collision rules as AddVolume.
func (s *Store) UpdateVolume(appID int64, name, volPath string, sizeGB int) (Volume, error) {
	v, err := s.volumeService().Update(context.Background(), appID, name, volPath, sizeGB)
	return v, mapVolumeError(err)
}

// ListVolumes returns appID's volumes ordered by name.
func (s *Store) ListVolumes(appID int64) ([]Volume, error) {
	return s.volumeService().List(context.Background(), appID)
}

// DeleteVolume removes appID's volume named name. ErrNotFound when absent.
func (s *Store) DeleteVolume(appID int64, name string) error {
	return mapVolumeError(s.volumeService().Delete(context.Background(), appID, name))
}

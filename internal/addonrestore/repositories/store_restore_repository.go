package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreRestoreRepository struct {
	store *store.Store
}

func NewStoreRestoreRepository(st *store.Store) *StoreRestoreRepository {
	return &StoreRestoreRepository{store: st}
}

func (r *StoreRestoreRepository) GetAddon(_ context.Context, projectID int64, name string) (Addon, error) {
	a, err := r.store.GetAddon(projectID, name)
	if errors.Is(err, store.ErrNotFound) {
		return Addon{}, ErrNotFound
	}
	if err != nil {
		return Addon{}, err
	}
	return Addon{ID: a.ID, ProjectID: a.ProjectID, EnvironmentID: a.EnvironmentID, Name: a.Name, Type: a.Type}, nil
}

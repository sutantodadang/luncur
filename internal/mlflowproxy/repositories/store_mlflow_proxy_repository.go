package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreMLflowProxyRepository struct {
	store *store.Store
}

func NewStoreMLflowProxyRepository(st *store.Store) *StoreMLflowProxyRepository {
	return &StoreMLflowProxyRepository{store: st}
}

func (r *StoreMLflowProxyRepository) ListProjects(context.Context) ([]store.Project, error) {
	return r.store.ListProjects()
}

func (r *StoreMLflowProxyRepository) IsMember(_ context.Context, projectID, userID int64) (bool, error) {
	return r.store.IsMember(projectID, userID)
}

func (r *StoreMLflowProxyRepository) GetAddon(_ context.Context, projectID int64, name string) (store.Addon, error) {
	a, err := r.store.GetAddon(projectID, name)
	if errors.Is(err, store.ErrNotFound) {
		return store.Addon{}, ErrNotFound
	}
	return a, err
}

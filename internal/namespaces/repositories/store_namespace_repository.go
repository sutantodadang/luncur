package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreNamespaceRepository struct {
	store *store.Store
}

func NewStoreNamespaceRepository(st *store.Store) *StoreNamespaceRepository {
	return &StoreNamespaceRepository{store: st}
}

func (r *StoreNamespaceRepository) GetEnvironmentByID(_ context.Context, id int64) (store.Environment, error) {
	return r.store.GetEnvironmentByID(id)
}

func (r *StoreNamespaceRepository) GetProjectByID(_ context.Context, id int64) (store.Project, error) {
	return r.store.GetProjectByID(id)
}

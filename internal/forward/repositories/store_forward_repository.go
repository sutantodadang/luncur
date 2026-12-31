package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreForwardRepository struct {
	store *store.Store
}

func NewStoreForwardRepository(st *store.Store) *StoreForwardRepository {
	return &StoreForwardRepository{store: st}
}

func (r *StoreForwardRepository) GetSetting(_ context.Context, key string) (string, error) {
	return r.store.GetSetting(key)
}

func (r *StoreForwardRepository) GetProject(_ context.Context, name string) (store.Project, error) {
	return r.store.GetProject(name)
}

func (r *StoreForwardRepository) GetApp(_ context.Context, projectID int64, name string) (store.App, error) {
	return r.store.GetApp(projectID, name)
}

func (r *StoreForwardRepository) GetEnvironmentByID(_ context.Context, id int64) (store.Environment, error) {
	return r.store.GetEnvironmentByID(id)
}

func (r *StoreForwardRepository) GetProjectByID(_ context.Context, id int64) (store.Project, error) {
	return r.store.GetProjectByID(id)
}

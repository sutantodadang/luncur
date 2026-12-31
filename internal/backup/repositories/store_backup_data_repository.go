package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

// StoreBackupDataRepository adapts read-only store queries for backups.
type StoreBackupDataRepository struct {
	store *store.Store
}

func NewStoreBackupDataRepository(st *store.Store) *StoreBackupDataRepository {
	return &StoreBackupDataRepository{store: st}
}

func (r *StoreBackupDataRepository) AllAddons(ctx context.Context) ([]Addon, error) {
	addons, err := r.store.AllAddons()
	if err != nil {
		return nil, err
	}
	out := make([]Addon, len(addons))
	for i, a := range addons {
		out[i] = Addon{ID: a.ID, ProjectID: a.ProjectID, EnvironmentID: a.EnvironmentID, Name: a.Name, Type: a.Type}
	}
	return out, nil
}

func (r *StoreBackupDataRepository) ProjectByID(ctx context.Context, id int64) (Project, error) {
	p, err := r.store.GetProjectByID(id)
	if err != nil {
		return Project{}, err
	}
	return Project{ID: p.ID, Name: p.Name, Namespace: p.Namespace}, nil
}

func (r *StoreBackupDataRepository) EnvironmentByID(ctx context.Context, id int64) (Environment, error) {
	env, err := r.store.GetEnvironmentByID(id)
	if err != nil {
		return Environment{}, err
	}
	return Environment{Namespace: env.Namespace}, nil
}

func (r *StoreBackupDataRepository) Setting(ctx context.Context, key string) (string, error) {
	return r.store.GetSetting(key)
}

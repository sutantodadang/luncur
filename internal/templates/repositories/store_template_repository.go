package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreTemplateRepository struct {
	store *store.Store
}

func NewStoreTemplateRepository(st *store.Store) *StoreTemplateRepository {
	return &StoreTemplateRepository{store: st}
}

func (r *StoreTemplateRepository) AppExists(_ context.Context, envID int64, name string) (bool, error) {
	_, err := r.store.GetAppInEnv(envID, name)
	return err == nil, nil
}

func (r *StoreTemplateRepository) CreateApp(_ context.Context, envID int64, name string, port int) (App, error) {
	a, err := r.store.CreateAppInEnv(envID, name, port, "web", "")
	if err != nil {
		return App{}, err
	}
	return App{ID: a.ID, Name: a.Name, Ejected: a.Ejected}, nil
}

func (r *StoreTemplateRepository) SetHealthPath(_ context.Context, appID int64, path string) error {
	return r.store.SetHealthPath(appID, path)
}

func (r *StoreTemplateRepository) SetResources(_ context.Context, appID int64, cpuMilli, memoryMB int64) error {
	return r.store.SetResources(appID, cpuMilli, memoryMB)
}

func (r *StoreTemplateRepository) AddVolume(_ context.Context, appID int64, name, path string, sizeGB int) error {
	_, err := r.store.AddVolume(appID, name, path, sizeGB)
	return err
}

func (r *StoreTemplateRepository) CreateDeployment(_ context.Context, appID int64, image string, userID int64) (Deployment, error) {
	d, err := r.store.CreateDeployment(appID, "deploying", image, userID)
	if err != nil {
		return Deployment{}, err
	}
	return Deployment{ID: d.ID, Seq: d.Seq}, nil
}

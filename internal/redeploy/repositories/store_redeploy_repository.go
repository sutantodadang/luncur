package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreRedeployRepository struct {
	store *store.Store
}

func NewStoreRedeployRepository(st *store.Store) *StoreRedeployRepository {
	return &StoreRedeployRepository{store: st}
}

func mapDeployment(d store.Deployment) Deployment {
	return Deployment{
		ID: d.ID, AppID: d.AppID, Seq: d.Seq, Status: d.Status, ImageRef: d.ImageRef,
	}
}

func mapEnvironment(e store.Environment) Environment {
	return Environment{ID: e.ID, Name: e.Name, Namespace: e.Namespace}
}

func mapErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (r *StoreRedeployRepository) LatestDeployment(_ context.Context, appID int64) (Deployment, error) {
	d, err := r.store.LatestDeployment(appID)
	if err != nil {
		return Deployment{}, mapErr(err)
	}
	return mapDeployment(d), nil
}

func (r *StoreRedeployRepository) CreateDeployment(_ context.Context, appID int64, status, imageRef string, createdBy int64) (Deployment, error) {
	d, err := r.store.CreateDeployment(appID, status, imageRef, createdBy)
	if err != nil {
		return Deployment{}, mapErr(err)
	}
	return mapDeployment(d), nil
}

func (r *StoreRedeployRepository) GetEnvironmentByID(_ context.Context, id int64) (Environment, error) {
	e, err := r.store.GetEnvironmentByID(id)
	if err != nil {
		return Environment{}, mapErr(err)
	}
	return mapEnvironment(e), nil
}

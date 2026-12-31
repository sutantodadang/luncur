package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreRollbackRepository struct {
	store *store.Store
}

func NewStoreRollbackRepository(st *store.Store) *StoreRollbackRepository {
	return &StoreRollbackRepository{store: st}
}

func mapDeployment(d store.Deployment) Deployment {
	return Deployment{
		ID: d.ID, AppID: d.AppID, Seq: d.Seq, Status: d.Status,
		ImageRef: d.ImageRef, RolledBackFrom: d.RolledBackFrom,
	}
}

func mapErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (r *StoreRollbackRepository) GetDeployment(_ context.Context, id string) (Deployment, error) {
	d, err := r.store.GetDeployment(id)
	if err != nil {
		return Deployment{}, mapErr(err)
	}
	return mapDeployment(d), nil
}

func (r *StoreRollbackRepository) LatestDeployment(_ context.Context, appID int64) (Deployment, error) {
	d, err := r.store.LatestDeployment(appID)
	if err != nil {
		return Deployment{}, mapErr(err)
	}
	return mapDeployment(d), nil
}

func (r *StoreRollbackRepository) ListDeployments(_ context.Context, appID int64) ([]Deployment, error) {
	list, err := r.store.ListDeployments(appID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]Deployment, len(list))
	for i, d := range list {
		out[i] = mapDeployment(d)
	}
	return out, nil
}

func (r *StoreRollbackRepository) CreateRollbackDeployment(_ context.Context, appID int64, imageRef string, createdBy int64, rolledBackFrom string) (Deployment, error) {
	d, err := r.store.CreateRollbackDeployment(appID, imageRef, createdBy, rolledBackFrom)
	if err != nil {
		return Deployment{}, mapErr(err)
	}
	return mapDeployment(d), nil
}

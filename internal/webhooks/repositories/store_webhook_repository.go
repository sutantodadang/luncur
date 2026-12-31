package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreWebhookRepository struct {
	store *store.Store
}

func NewStoreWebhookRepository(st *store.Store) *StoreWebhookRepository {
	return &StoreWebhookRepository{store: st}
}

func (r *StoreWebhookRepository) SetSecret(_ context.Context, appID int64, sealed []byte) error {
	return r.store.SetWebhookSecret(appID, sealed)
}

func (r *StoreWebhookRepository) GetProject(_ context.Context, name string) (Project, error) {
	p, err := r.store.GetProject(name)
	if errors.Is(err, store.ErrNotFound) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, err
	}
	return Project{ID: p.ID, Name: p.Name}, nil
}

func (r *StoreWebhookRepository) GetApp(_ context.Context, projectID int64, name string) (App, error) {
	a, err := r.store.GetApp(projectID, name)
	if errors.Is(err, store.ErrNotFound) {
		return App{}, ErrNotFound
	}
	if err != nil {
		return App{}, err
	}
	return App{
		ID: a.ID, Name: a.Name, SourceType: a.SourceType, GitBranch: a.GitBranch,
		Ejected: a.Ejected, WebhookSecret: a.WebhookSecret, EnvironmentID: a.EnvironmentID,
	}, nil
}

func (r *StoreWebhookRepository) LatestDeployment(_ context.Context, appID int64) (Deployment, error) {
	d, err := r.store.LatestDeployment(appID)
	if errors.Is(err, store.ErrNotFound) {
		return Deployment{}, ErrNotFound
	}
	if err != nil {
		return Deployment{}, err
	}
	return Deployment{ID: d.ID, Status: d.Status}, nil
}

func (r *StoreWebhookRepository) RecordDelivery(_ context.Context, key string) (bool, error) {
	return r.store.RecordWebhookDelivery(key)
}

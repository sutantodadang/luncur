// Package repositories defines custom-domain persistence contracts.
package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type Repository interface {
	AddDomain(ctx context.Context, appID int64, hostname string) (store.Domain, error)
	SetDomainCert(ctx context.Context, id int64, status, certErr, expiresAt string) error
	ListDomains(ctx context.Context, appID int64) ([]store.Domain, error)
	DeleteDomain(ctx context.Context, appID int64, hostname string) error
	GetSetting(ctx context.Context, key string) (string, error)
}

type StoreDomainRepository struct {
	store *store.Store
}

func NewStoreDomainRepository(st *store.Store) *StoreDomainRepository {
	return &StoreDomainRepository{store: st}
}

func (r *StoreDomainRepository) AddDomain(_ context.Context, appID int64, hostname string) (store.Domain, error) {
	return r.store.AddDomain(appID, hostname)
}

func (r *StoreDomainRepository) SetDomainCert(_ context.Context, id int64, status, certErr, expiresAt string) error {
	return r.store.SetDomainCert(id, status, certErr, expiresAt)
}

func (r *StoreDomainRepository) ListDomains(_ context.Context, appID int64) ([]store.Domain, error) {
	return r.store.ListDomains(appID)
}

func (r *StoreDomainRepository) DeleteDomain(_ context.Context, appID int64, hostname string) error {
	return r.store.DeleteDomain(appID, hostname)
}

func (r *StoreDomainRepository) GetSetting(_ context.Context, key string) (string, error) {
	return r.store.GetSetting(key)
}

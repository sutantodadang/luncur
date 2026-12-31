package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreHealthRepository struct {
	store *store.Store
}

func NewStoreHealthRepository(st *store.Store) *StoreHealthRepository {
	return &StoreHealthRepository{store: st}
}

func (r *StoreHealthRepository) SetHealthPath(ctx context.Context, appID int64, path string) error {
	return r.store.SetHealthPath(appID, path)
}

package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreSettingsRepository struct {
	store *store.Store
}

func NewStoreSettingsRepository(st *store.Store) *StoreSettingsRepository {
	return &StoreSettingsRepository{store: st}
}

func (r *StoreSettingsRepository) GetSetting(ctx context.Context, key string) (string, error) {
	return r.store.GetSetting(key)
}

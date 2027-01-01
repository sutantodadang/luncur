package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreGitTokenRepository struct {
	store *store.Store
}

func NewStoreGitTokenRepository(st *store.Store) *StoreGitTokenRepository {
	return &StoreGitTokenRepository{store: st}
}

func (r *StoreGitTokenRepository) SetGitToken(_ context.Context, appID int64, sealed []byte) error {
	return r.store.SetGitToken(appID, sealed)
}

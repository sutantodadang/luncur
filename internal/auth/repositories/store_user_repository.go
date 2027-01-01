package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreUserRepository struct {
	store *store.Store
}

func NewStoreUserRepository(st *store.Store) *StoreUserRepository {
	return &StoreUserRepository{store: st}
}

func (r *StoreUserRepository) Authenticate(_ context.Context, email, password string) (User, error) {
	u, err := r.store.Authenticate(email, password)
	if errors.Is(err, store.ErrAuthFailed) {
		return User{}, ErrAuthFailed
	}
	if err != nil {
		return User{}, err
	}
	return User{ID: u.ID, Email: u.Email, Role: u.Role}, nil
}

package repositories

import (
	"context"
	"errors"
	"strings"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreAccountRepository struct {
	store *store.Store
}

func NewStoreAccountRepository(st *store.Store) *StoreAccountRepository {
	return &StoreAccountRepository{store: st}
}

func (r *StoreAccountRepository) Authenticate(ctx context.Context, email, password string) error {
	_, err := r.store.Authenticate(email, password)
	if errors.Is(err, store.ErrAuthFailed) {
		return ErrAuthFailed
	}
	return err
}

func (r *StoreAccountRepository) UpdatePassword(ctx context.Context, userID int64, password string) error {
	err := r.store.UpdatePassword(userID, password)
	var ve *store.ValidationError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return ErrNotFound
	case errors.As(err, &ve):
		return &ValidationError{Message: ve.Error()}
	}
	return err
}

func (r *StoreAccountRepository) UpdateEmail(ctx context.Context, userID int64, email string) error {
	err := r.store.UpdateEmail(userID, email)
	var ve *store.ValidationError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return ErrNotFound
	case err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: users.email"):
		return ErrEmailTaken
	case errors.As(err, &ve):
		return &ValidationError{Message: ve.Error()}
	}
	return err
}

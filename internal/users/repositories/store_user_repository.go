package repositories

import (
	"context"
	"errors"
	"strings"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreUserRepository struct {
	store *store.Store
}

func NewStoreUserRepository(st *store.Store) *StoreUserRepository {
	return &StoreUserRepository{store: st}
}

func mapUser(u store.User) User {
	return User{ID: u.ID, Email: u.Email, Role: u.Role}
}

func mapUserInfo(u store.UserInfo) User {
	return User{ID: u.ID, Email: u.Email, Role: u.Role, CreatedAt: u.CreatedAt, TokenCount: u.TokenCount}
}

func (r *StoreUserRepository) Create(_ context.Context, email, password, role string) (User, error) {
	u, err := r.store.CreateUser(email, password, role)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: users.email") {
			return User{}, ErrEmailTaken
		}
		var ve *store.ValidationError
		if errors.As(err, &ve) {
			return User{}, &ValidationError{Message: ve.Error()}
		}
		return User{}, err
	}
	return mapUser(u), nil
}

func (r *StoreUserRepository) List(context.Context) ([]User, error) {
	list, err := r.store.ListUsers()
	if err != nil {
		return nil, err
	}
	out := make([]User, len(list))
	for i, u := range list {
		out[i] = mapUserInfo(u)
	}
	return out, nil
}

func (r *StoreUserRepository) Delete(_ context.Context, id int64) error {
	err := r.store.DeleteUser(id)
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

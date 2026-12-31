// Package repositories defines user management persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var (
	ErrEmailTaken = errors.New("email already exists")
	ErrNotFound   = errors.New("not found")
)

type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

type User struct {
	ID         int64
	Email      string
	Role       string
	CreatedAt  string
	TokenCount int64
}

type Repository interface {
	Create(ctx context.Context, email, password, role string) (User, error)
	List(ctx context.Context) ([]User, error)
	Delete(ctx context.Context, id int64) error
}

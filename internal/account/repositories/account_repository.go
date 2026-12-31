// Package repositories defines account credential contracts and providers.
package repositories

import (
	"context"
	"errors"
)

var (
	ErrAuthFailed = errors.New("account authentication failed")
	ErrNotFound   = errors.New("user not found")
	ErrEmailTaken = errors.New("email already exists")
)

type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

type AccountRepository interface {
	Authenticate(ctx context.Context, email, password string) error
	UpdatePassword(ctx context.Context, userID int64, password string) error
	UpdateEmail(ctx context.Context, userID int64, email string) error
}

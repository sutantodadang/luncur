// Package repositories defines authentication persistence contracts and adapters.
package repositories

import (
	"context"
	"errors"
)

var (
	ErrAuthFailed   = errors.New("authentication failed")
	ErrInvalidToken = errors.New("invalid token")
)

type User struct {
	ID    int64
	Email string
	Role  string
}

type UserRepository interface {
	Authenticate(ctx context.Context, email, password string) (User, error)
}

type TokenRepository interface {
	IssueAPI(ctx context.Context, userID int64, name string) (string, error)
	Validate(ctx context.Context, plaintext string) (User, error)
}

type RateLimiter interface {
	Allow(key string) bool
}

// RateLimiterFunc adapts a plain predicate to the RateLimiter contract.
type RateLimiterFunc func(key string) bool

func (f RateLimiterFunc) Allow(key string) bool { return f(key) }

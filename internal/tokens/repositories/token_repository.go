// Package repositories defines API/session token persistence contracts and providers.
package repositories

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound   = errors.New("token not found")
	ErrAuthFailed = errors.New("token authentication failed")
)

// TokenInfo is the listing view of a token - never the hash.
type TokenInfo struct {
	ID         int64
	Name       string
	CreatedAt  string
	LastUsedAt string
	ExpiresAt  string
}

// User is the identity resolved from a valid token.
type User struct {
	ID    int64
	Email string
	Role  string
}

// TokenRepository stores hashed tokens and resolves active tokens to users.
type TokenRepository interface {
	Create(ctx context.Context, userID int64, hash, name string, expiresAt time.Time) error
	UserForHash(ctx context.Context, hash string) (User, error)
	List(ctx context.Context, userID int64) ([]TokenInfo, error)
	Revoke(ctx context.Context, userID, id int64) error
}

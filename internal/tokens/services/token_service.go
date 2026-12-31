// Package services contains API/session token lifecycle policy.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/tokens/repositories"
)

var (
	ErrNotFound   = errors.New("token not found")
	ErrAuthFailed = errors.New("token authentication failed")
)

// TokenService is the application boundary for token issuance and revocation.
type TokenService interface {
	CreateAPI(ctx context.Context, userID int64, name string) (string, error)
	CreateSession(ctx context.Context, userID int64, name string) (string, error)
	Authenticate(ctx context.Context, plaintext string) (repositories.User, error)
	List(ctx context.Context, userID int64) ([]repositories.TokenInfo, error)
	Revoke(ctx context.Context, userID, id int64) error
}

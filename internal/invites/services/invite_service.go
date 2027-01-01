// Package services contains invite issuance and lifecycle policy.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/invites/repositories"
)

var ErrNotFound = errors.New("invite not found")

type InviteService interface {
	Create(ctx context.Context, role string, createdBy int64) (repositories.Invite, error)
	List(ctx context.Context) ([]repositories.Invite, error)
	GetValid(ctx context.Context, token string) (repositories.Invite, error)
	MarkUsed(ctx context.Context, token string, userID int64) error
	Revoke(ctx context.Context, token string) error
}

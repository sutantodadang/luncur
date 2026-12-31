// Package repositories defines invite persistence contracts and providers.
package repositories

import (
	"context"
	"errors"
	"time"
)

var ErrNotFound = errors.New("invite not found")

type Invite struct {
	Token     string
	Role      string
	ExpiresAt string
	CreatedBy int64
	UsedBy    int64
	UsedAt    string
}

type InviteRepository interface {
	Create(ctx context.Context, token, role string, createdBy int64, expiresAt time.Time) (Invite, error)
	List(ctx context.Context) ([]Invite, error)
	GetValid(ctx context.Context, token string) (Invite, error)
	MarkUsed(ctx context.Context, token string, userID int64) error
	Revoke(ctx context.Context, token string) error
}

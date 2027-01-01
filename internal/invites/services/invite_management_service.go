package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/sutantodadang/luncur/internal/invites/repositories"
)

const inviteLifetime = 7 * 24 * time.Hour

type InviteManagementService struct {
	repository repositories.InviteRepository
	now        func() time.Time
}

func NewInviteManagementService(repository repositories.InviteRepository) *InviteManagementService {
	return &InviteManagementService{repository: repository, now: time.Now}
}

// Create mints a 7-day, single-use role-carrying invite token.
func (s *InviteManagementService) Create(ctx context.Context, role string, createdBy int64) (repositories.Invite, error) {
	if role != "admin" && role != "member" {
		return repositories.Invite{}, fmt.Errorf("invalid role %q", role)
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return repositories.Invite{}, err
	}
	return s.repository.Create(ctx, hex.EncodeToString(raw), role, createdBy, s.now().UTC().Add(inviteLifetime))
}

func (s *InviteManagementService) List(ctx context.Context) ([]repositories.Invite, error) {
	return s.repository.List(ctx)
}

func (s *InviteManagementService) GetValid(ctx context.Context, token string) (repositories.Invite, error) {
	inv, err := s.repository.GetValid(ctx, token)
	if errors.Is(err, repositories.ErrNotFound) {
		return repositories.Invite{}, ErrNotFound
	}
	return inv, err
}

func (s *InviteManagementService) MarkUsed(ctx context.Context, token string, userID int64) error {
	err := s.repository.MarkUsed(ctx, token, userID)
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *InviteManagementService) Revoke(ctx context.Context, token string) error {
	err := s.repository.Revoke(ctx, token)
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

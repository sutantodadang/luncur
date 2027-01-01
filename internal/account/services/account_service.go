// Package services contains account credential change policy.
package services

import (
	"context"
	"errors"
	"strings"

	"github.com/sutantodadang/luncur/internal/account/repositories"
)

var (
	ErrAuthFailed = errors.New("account authentication failed")
	ErrNotFound   = errors.New("user not found")
	ErrEmailTaken = errors.New("email already exists")
)

type ValidationError = repositories.ValidationError

type AccountService interface {
	ChangePassword(ctx context.Context, userID int64, email, oldPassword, newPassword string) error
	ChangeEmail(ctx context.Context, userID int64, email, password, newEmail string) (string, error)
	AdminSetPassword(ctx context.Context, userID int64, password string) error
}

type AccountManagementService struct {
	repository repositories.AccountRepository
}

func NewAccountManagementService(repository repositories.AccountRepository) *AccountManagementService {
	return &AccountManagementService{repository: repository}
}

func (s *AccountManagementService) ChangePassword(ctx context.Context, userID int64, email, oldPassword, newPassword string) error {
	if err := s.repository.Authenticate(ctx, email, oldPassword); err != nil {
		if errors.Is(err, repositories.ErrAuthFailed) {
			return ErrAuthFailed
		}
		return err
	}
	return s.mapError(s.repository.UpdatePassword(ctx, userID, newPassword))
}

func (s *AccountManagementService) ChangeEmail(ctx context.Context, userID int64, email, password, newEmail string) (string, error) {
	if err := s.repository.Authenticate(ctx, email, password); err != nil {
		if errors.Is(err, repositories.ErrAuthFailed) {
			return "", ErrAuthFailed
		}
		return "", err
	}
	normalized := strings.ToLower(strings.TrimSpace(newEmail))
	if err := s.mapError(s.repository.UpdateEmail(ctx, userID, newEmail)); err != nil {
		return "", err
	}
	return normalized, nil
}

func (s *AccountManagementService) AdminSetPassword(ctx context.Context, userID int64, password string) error {
	return s.mapError(s.repository.UpdatePassword(ctx, userID, password))
}

func (s *AccountManagementService) mapError(err error) error {
	switch {
	case errors.Is(err, repositories.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, repositories.ErrEmailTaken):
		return ErrEmailTaken
	case errors.Is(err, repositories.ErrAuthFailed):
		return ErrAuthFailed
	}
	return err
}

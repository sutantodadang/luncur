package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/sutantodadang/luncur/internal/tokens/repositories"
)

const (
	apiTokenLifetime     = 90 * 24 * time.Hour
	sessionTokenLifetime = 7 * 24 * time.Hour
)

// TokenManagementService mints opaque tokens, stores only their SHA-256 hash
// and maps repository errors to domain errors.
type TokenManagementService struct {
	repository repositories.TokenRepository
	now        func() time.Time
}

func NewTokenManagementService(repository repositories.TokenRepository) *TokenManagementService {
	return &TokenManagementService{repository: repository, now: time.Now}
}

func (s *TokenManagementService) CreateAPI(ctx context.Context, userID int64, name string) (string, error) {
	return s.create(ctx, userID, name, apiTokenLifetime)
}

func (s *TokenManagementService) CreateSession(ctx context.Context, userID int64, name string) (string, error) {
	return s.create(ctx, userID, name, sessionTokenLifetime)
}

func (s *TokenManagementService) create(ctx context.Context, userID int64, name string, lifetime time.Duration) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	plaintext := "lcr_" + hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(plaintext))
	hash := hex.EncodeToString(sum[:])
	if err := s.repository.Create(ctx, userID, hash, name, s.now().UTC().Add(lifetime)); err != nil {
		return "", fmt.Errorf("insert token: %w", err)
	}
	return plaintext, nil
}

func (s *TokenManagementService) Authenticate(ctx context.Context, plaintext string) (repositories.User, error) {
	sum := sha256.Sum256([]byte(plaintext))
	user, err := s.repository.UserForHash(ctx, hex.EncodeToString(sum[:]))
	if errors.Is(err, repositories.ErrAuthFailed) {
		return repositories.User{}, ErrAuthFailed
	}
	return user, err
}

func (s *TokenManagementService) List(ctx context.Context, userID int64) ([]repositories.TokenInfo, error) {
	return s.repository.List(ctx, userID)
}

func (s *TokenManagementService) Revoke(ctx context.Context, userID, id int64) error {
	err := s.repository.Revoke(ctx, userID, id)
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

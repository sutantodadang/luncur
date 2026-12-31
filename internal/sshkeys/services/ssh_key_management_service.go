package services

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sutantodadang/luncur/internal/sshkeys/repositories"
	"golang.org/x/crypto/ssh"
)

// SSHKeyManagementService validates authorized_keys entries, fingerprints them
// and enforces per-user ownership through the repository.
type SSHKeyManagementService struct {
	repository repositories.SSHKeyRepository
}

func NewSSHKeyManagementService(repository repositories.SSHKeyRepository) *SSHKeyManagementService {
	return &SSHKeyManagementService{repository: repository}
}

func (s *SSHKeyManagementService) Add(ctx context.Context, userID int64, name, publicKey string) (repositories.SSHKey, error) {
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKey))
	if err != nil {
		return repositories.SSHKey{}, fmt.Errorf("invalid public key: %w", err)
	}
	fingerprint := ssh.FingerprintSHA256(pk)
	normalized := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))
	key, err := s.repository.Create(ctx, userID, name, normalized, fingerprint)
	if errors.Is(err, repositories.ErrDuplicate) {
		return repositories.SSHKey{}, ErrDuplicateKey
	}
	return key, err
}

func (s *SSHKeyManagementService) List(ctx context.Context, userID int64) ([]repositories.SSHKey, error) {
	return s.repository.List(ctx, userID)
}

func (s *SSHKeyManagementService) Delete(ctx context.Context, userID, id int64) error {
	err := s.repository.Delete(ctx, userID, id)
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *SSHKeyManagementService) UserForFingerprint(ctx context.Context, fingerprint string) (repositories.User, error) {
	user, err := s.repository.UserByFingerprint(ctx, fingerprint)
	if errors.Is(err, repositories.ErrNotFound) {
		return repositories.User{}, ErrAuthFailed
	}
	return user, err
}

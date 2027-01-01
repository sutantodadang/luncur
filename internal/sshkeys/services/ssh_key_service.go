// Package services contains SSH key validation and management policy.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/sshkeys/repositories"
)

var (
	ErrNotFound     = errors.New("ssh key not found")
	ErrAuthFailed   = errors.New("ssh authentication failed")
	ErrDuplicateKey = errors.New("this public key is already registered")
)

// SSHKeyService is the application boundary for user SSH key management.
type SSHKeyService interface {
	Add(ctx context.Context, userID int64, name, publicKey string) (repositories.SSHKey, error)
	List(ctx context.Context, userID int64) ([]repositories.SSHKey, error)
	Delete(ctx context.Context, userID, id int64) error
	UserForFingerprint(ctx context.Context, fingerprint string) (repositories.User, error)
}

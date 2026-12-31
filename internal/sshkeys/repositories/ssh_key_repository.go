// Package repositories defines SSH key persistence contracts and providers.
package repositories

import (
	"context"
	"errors"
)

var (
	ErrNotFound  = errors.New("ssh key not found")
	ErrDuplicate = errors.New("ssh key already registered")
)

// SSHKey is a user's public key for git-push authentication.
type SSHKey struct {
	ID          int64
	UserID      int64
	Name        string
	PublicKey   string
	Fingerprint string
	CreatedAt   string
}

// User is the identity resolved from an SSH key fingerprint.
type User struct {
	ID    int64
	Email string
	Role  string
}

// SSHKeyRepository owns SSH public key storage and fingerprint lookup.
type SSHKeyRepository interface {
	Create(ctx context.Context, userID int64, name, publicKey, fingerprint string) (SSHKey, error)
	List(ctx context.Context, userID int64) ([]SSHKey, error)
	Delete(ctx context.Context, userID, id int64) error
	UserByFingerprint(ctx context.Context, fingerprint string) (User, error)
}

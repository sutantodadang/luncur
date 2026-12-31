// Package repositories defines DNS provider setting and sealed-secret read contracts.
package repositories

import (
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

var ErrNotFound = store.ErrNotFound

var ErrSecretsUnavailable = errors.New("sealed settings unavailable")

type SecretReader interface {
	ReadSecret(key string) (string, error)
}

type Repository interface {
	GetSetting(key string) (string, error)
	ReadSecret(key string) (string, error)
}

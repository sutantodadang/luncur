// Package services decrypts saved install settings for callers.
package services

import (
	"github.com/sutantodadang/luncur/internal/secret"
	"github.com/sutantodadang/luncur/internal/settings/repositories"
)

type SettingSecretService struct {
	repository repositories.SettingSecretReader
	sealer     *secret.Sealer
}

func NewSettingSecretService(repository repositories.SettingSecretReader, sealer *secret.Sealer) *SettingSecretService {
	return &SettingSecretService{repository: repository, sealer: sealer}
}

func (s *SettingSecretService) ReadSecret(key string) (string, error) {
	sealed, err := s.repository.ReadSealedSecret(key)
	if err != nil {
		return "", err
	}
	if s.sealer == nil {
		return "", secret.ErrSealerUnavailable
	}
	plaintext, err := s.sealer.Open(sealed)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

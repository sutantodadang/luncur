// Package repositories reads encrypted install settings from storage.
package repositories

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/sutantodadang/luncur/internal/store"
)

type SettingSecretRepository struct {
	store *store.Store
}

func NewSettingSecretRepository(st *store.Store) *SettingSecretRepository {
	return &SettingSecretRepository{store: st}
}

func (r *SettingSecretRepository) ReadSealedSecret(key string) ([]byte, error) {
	value, err := r.store.GetSetting(key)
	if err != nil {
		return nil, err
	}
	raw, ok := strings.CutPrefix(value, "sealed:")
	if !ok {
		return nil, fmt.Errorf("%s is not sealed", key)
	}
	return hex.DecodeString(raw)
}

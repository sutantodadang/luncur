package repositories

import "github.com/sutantodadang/luncur/internal/store"

type StoreDNSProviderRepository struct {
	store   *store.Store
	secrets SecretReader
}

func NewStoreDNSProviderRepository(st *store.Store, secrets SecretReader) *StoreDNSProviderRepository {
	return &StoreDNSProviderRepository{store: st, secrets: secrets}
}

func (r *StoreDNSProviderRepository) GetSetting(key string) (string, error) {
	if r.store == nil {
		return "", store.ErrNotFound
	}
	return r.store.GetSetting(key)
}

func (r *StoreDNSProviderRepository) ReadSecret(key string) (string, error) {
	if r.secrets == nil {
		return "", ErrSecretsUnavailable
	}
	return r.secrets.ReadSecret(key)
}

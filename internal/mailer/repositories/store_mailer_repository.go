package repositories

import "github.com/sutantodadang/luncur/internal/store"

type StoreMailerRepository struct {
	store   *store.Store
	secrets SecretReader
}

func NewStoreMailerRepository(st *store.Store, secrets SecretReader) *StoreMailerRepository {
	return &StoreMailerRepository{store: st, secrets: secrets}
}

func (r *StoreMailerRepository) GetSetting(key string) (string, error) {
	if r.store == nil {
		return "", store.ErrNotFound
	}
	return r.store.GetSetting(key)
}

func (r *StoreMailerRepository) ReadSecret(key string) (string, error) {
	if r.secrets == nil {
		return "", ErrSecretsUnavailable
	}
	return r.secrets.ReadSecret(key)
}

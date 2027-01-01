package store

import (
	"context"
	"errors"

	appenvrepositories "github.com/sutantodadang/luncur/internal/appenv/repositories"
	appenvservices "github.com/sutantodadang/luncur/internal/appenv/services"
)

func (s *Store) appEnvService() *appenvservices.Service {
	return appenvservices.NewService(appenvrepositories.NewSQLiteAppEnvRepository(s.db))
}

// mapAppEnvError preserves store's public error contract: caller-input
// rejections stay *ValidationError and missing rows stay ErrNotFound.
func mapAppEnvError(err error) error {
	if err == nil {
		return nil
	}
	var ve *appenvservices.ValidationError
	if errors.As(err, &ve) {
		return validationErrorf("%s", ve.Message)
	}
	if errors.Is(err, appenvrepositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// SetEnv upserts one env var. Values arrive already sealed - the store
// never sees plaintext.
func (s *Store) SetEnv(appID int64, key string, sealed []byte) error {
	return mapAppEnvError(s.appEnvService().SetEnv(context.Background(), appID, key, sealed))
}

func (s *Store) UnsetEnv(appID int64, key string) error {
	return mapAppEnvError(s.appEnvService().UnsetEnv(context.Background(), appID, key))
}

// ReplaceEnv swaps an app's entire env-var set for vars in one transaction:
// every existing row is deleted, then each entry inserted. Values are
// sealed bytes - same contract as SetEnv. Keys are validated up front so an
// invalid key rejects the whole call without touching the existing set.
func (s *Store) ReplaceEnv(appID int64, vars map[string][]byte) error {
	return mapAppEnvError(s.appEnvService().ReplaceEnv(context.Background(), appID, vars))
}

func (s *Store) ListEnv(appID int64) (map[string][]byte, error) {
	return s.appEnvService().ListEnv(context.Background(), appID)
}

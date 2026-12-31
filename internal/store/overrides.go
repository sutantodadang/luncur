package store

import (
	"context"
	"errors"

	overridesrepositories "github.com/sutantodadang/luncur/internal/overrides/repositories"
	overridesservices "github.com/sutantodadang/luncur/internal/overrides/services"
)

func (s *Store) overridesService() *overridesservices.Service {
	return overridesservices.NewService(overridesrepositories.NewSQLiteOverridesRepository(s.db))
}

// mapOverridesError preserves store's public error contract: caller-input
// rejections stay *ValidationError and missing rows stay ErrNotFound.
func mapOverridesError(err error) error {
	if err == nil {
		return nil
	}
	var ve *overridesservices.ValidationError
	if errors.As(err, &ve) {
		return validationErrorf("%s", ve.Message)
	}
	if errors.Is(err, overridesrepositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *Store) SetOverride(appID int64, kind, patchJSON string) error {
	return mapOverridesError(s.overridesService().SetOverride(context.Background(), appID, kind, patchJSON))
}

// ValidateOverride applies SetOverride's checks without storing anything:
// a supported kind, a JSON-object patch, and none of the fields that would
// escape the app's boundary (see rejectDangerousOverride).
func ValidateOverride(kind, patchJSON string) error {
	return mapOverridesError(overridesservices.ValidateOverride(kind, patchJSON))
}

func (s *Store) Overrides(appID int64) (map[string]string, error) {
	return s.overridesService().Overrides(context.Background(), appID)
}

func (s *Store) DeleteOverride(appID int64, kind string) error {
	return mapOverridesError(s.overridesService().DeleteOverride(context.Background(), appID, kind))
}

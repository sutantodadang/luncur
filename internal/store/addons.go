package store

import (
	"context"
	"errors"

	addonrepositories "github.com/sutantodadang/luncur/internal/addon/repositories"
	addonservices "github.com/sutantodadang/luncur/internal/addon/services"
)

// Addon is a project-level Postgres/Redis instance; credentials are sealed
// (same pattern as env_vars) and materialized into a K8s Secret at
// provision time.
type Addon = addonrepositories.Addon

func (s *Store) addonService() *addonservices.Service {
	return addonservices.NewService(addonrepositories.NewSQLiteRepository(s.db))
}

// mapAddonError preserves store's public error contract: missing rows stay
// ErrNotFound; validation errors keep their original messages.
func mapAddonError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, addonrepositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *Store) CreateAddon(projectID int64, typ, name, version string, sizeGB int, credsEnc []byte) (Addon, error) {
	a, err := s.addonService().CreateAddon(context.Background(), projectID, typ, name, version, sizeGB, credsEnc)
	return a, mapAddonError(err)
}

func (s *Store) GetAddon(projectID int64, name string) (Addon, error) {
	a, err := s.addonService().GetAddon(context.Background(), projectID, name)
	return a, mapAddonError(err)
}

func (s *Store) ListAddons(projectID int64) ([]Addon, error) {
	list, err := s.addonService().ListAddons(context.Background(), projectID)
	return list, mapAddonError(err)
}

// AllAddons returns every addon across all projects, ordered by id.
func (s *Store) AllAddons() ([]Addon, error) {
	list, err := s.addonService().AllAddons(context.Background())
	return list, mapAddonError(err)
}

func (s *Store) AddonsForApp(appID int64) ([]Addon, error) {
	list, err := s.addonService().AddonsForApp(context.Background(), appID)
	return list, mapAddonError(err)
}

// AddonsForEnv returns every addon actually provisioned into envID
// (Addon.EnvironmentID == envID) — the ones scoped to that environment's
// namespace, as opposed to ListAddons' whole-project view. Rows written
// before environment-scoped addon creation existed keep environment_id 0
// and never match here; backfillEnvironments re-parents those to each
// project's production environment at migration time.
func (s *Store) AddonsForEnv(envID int64) ([]Addon, error) {
	list, err := s.addonService().AddonsForEnv(context.Background(), envID)
	return list, mapAddonError(err)
}

// SetAddonEnvironmentID re-parents an addon to a different environment. The
// server layer calls this right after CreateAddon (which only takes a
// project_id) so a freshly provisioned addon is attributed to the caller's
// resolved environment instead of environment_id=0 — mirrors
// SetAppEnvironmentID.
func (s *Store) SetAddonEnvironmentID(id, envID int64) error {
	return mapAddonError(s.addonService().SetAddonEnvironmentID(context.Background(), id, envID))
}

// SetAddonVersion updates an addon's recorded version. The caller is
// responsible for re-rendering and applying the addon's manifests.
func (s *Store) SetAddonVersion(id int64, version string) error {
	return mapAddonError(s.addonService().SetAddonVersion(context.Background(), id, version))
}

func (s *Store) DeleteAddon(id int64) error {
	return mapAddonError(s.addonService().DeleteAddon(context.Background(), id))
}

func (s *Store) AttachAddon(addonID, appID int64) error {
	return mapAddonError(s.addonService().AttachAddon(context.Background(), addonID, appID))
}

func (s *Store) DetachAddon(addonID, appID int64) error {
	return mapAddonError(s.addonService().DetachAddon(context.Background(), addonID, appID))
}

// AppsForAddon lists the apps an addon is attached to.
func (s *Store) AppsForAddon(addonID int64) ([]App, error) {
	ids, err := s.addonService().AppIDsForAddon(context.Background(), addonID)
	if err != nil {
		return nil, mapAddonError(err)
	}
	out := make([]App, 0, len(ids))
	for _, id := range ids {
		a, err := s.GetAppByID(id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

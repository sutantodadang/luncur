package server

import (
	"context"

	"github.com/sutantodadang/luncur/internal/addonrestore/repositories"
	addonrestoreservices "github.com/sutantodadang/luncur/internal/addonrestore/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newAddonRestoreService(st *store.Store) addonrestoreservices.Service {
	return addonrestoreservices.NewService(addonrestoreservices.Dependencies{
		Repository:    repositories.NewStoreRestoreRepository(st),
		ExecAvailable: func() bool { return s.execer != nil },
		Restore: func(ctx context.Context, a repositories.Addon, dump []byte) error {
			return s.restoreAddon(ctx, store.Addon{
				ID: a.ID, ProjectID: a.ProjectID, EnvironmentID: a.EnvironmentID, Name: a.Name, Type: a.Type,
			}, dump)
		},
	})
}

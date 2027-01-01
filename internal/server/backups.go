package server

import (
	"context"

	backuprepositories "github.com/sutantodadang/luncur/internal/backup/repositories"
	backupservices "github.com/sutantodadang/luncur/internal/backup/services"
	"github.com/sutantodadang/luncur/internal/store"
)

var errRestoreUnsupported = backupservices.ErrRestoreUnsupported

func backupAddon(ad store.Addon) backuprepositories.Addon {
	return backuprepositories.Addon{
		ID: ad.ID, ProjectID: ad.ProjectID, EnvironmentID: ad.EnvironmentID,
		Name: ad.Name, Type: ad.Type,
	}
}

func (s *server) createBackup(ctx context.Context, upload bool) (backuprepositories.Backup, []string, error) {
	return s.backup.Create(ctx, upload)
}

func (s *server) pruneBackups(ctx context.Context) (int, error) {
	return s.backup.Prune(ctx)
}

func (s *server) dumpAddon(ctx context.Context, ad store.Addon) ([]byte, string, error) {
	return s.backup.DumpAddon(ctx, backupAddon(ad))
}

func (s *server) restoreAddon(ctx context.Context, ad store.Addon, dump []byte) error {
	return s.backup.RestoreAddon(ctx, backupAddon(ad), dump)
}

// runBackupSchedule performs one scheduled-backup tick.
func (s *server) runBackupSchedule(ctx context.Context) {
	if s.backupSchedule == nil {
		return
	}
	s.backupSchedule.RunOnce(ctx)
}

// StartBackups runs the daily backup loop.
func (s *server) StartBackups(ctx context.Context) {
	if s.backupSchedule == nil {
		return
	}
	s.backupSchedule.Run(ctx)
}

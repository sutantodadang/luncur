package server

import (
	"context"
	"log"
	"time"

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
	if s.backup == nil {
		return
	}
	due, err := s.backup.ScheduledDue(ctx)
	if err != nil {
		log.Printf("backup schedule: %v", err)
		return
	}
	if !due {
		return
	}
	if _, warnings, err := s.createBackup(ctx, true); err != nil {
		log.Printf("scheduled backup: %v", err)
		s.notify(notifyEvent{Event: "backup_failed", Project: "system", App: "backup", Err: err.Error()})
	} else if len(warnings) > 0 {
		log.Printf("scheduled backup warnings: %v", warnings)
	}
	if _, err := s.pruneBackups(ctx); err != nil {
		log.Printf("scheduled prune: %v", err)
	}
}

// StartBackups runs the daily backup loop.
func (s *server) StartBackups(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.runBackupSchedule(ctx)
		}
	}
}

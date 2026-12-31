// Package services contains backup archive, retention and restore policy.
package services

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
)

var (
	ErrNoDataDir          = errors.New("no data directory configured")
	ErrRestoreUnsupported = errors.New("addon-data restore is only supported for postgres and redis")
)

type BackupService interface {
	Create(ctx context.Context, upload bool) (repositories.Backup, []string, error)
	List(ctx context.Context) ([]repositories.Backup, error)
	Prune(ctx context.Context) (int, error)
	ScheduledDue(ctx context.Context) (bool, error)
	DumpAddon(ctx context.Context, addon repositories.Addon) ([]byte, string, error)
	RestoreAddon(ctx context.Context, addon repositories.Addon, dump []byte) error
	AddonNamespace(ctx context.Context, addon repositories.Addon) (string, error)
}

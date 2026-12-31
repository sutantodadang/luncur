package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
)

type fakeBackupRepo struct {
	backups   []repositories.Backup
	created   []string
	deleted   []int64
	snapshot  bool
	createErr error
}

func (f *fakeBackupRepo) Create(_ context.Context, path string, size int64, uploaded bool) (repositories.Backup, error) {
	if f.createErr != nil {
		return repositories.Backup{}, f.createErr
	}
	f.created = append(f.created, path)
	b := repositories.Backup{ID: int64(len(f.backups) + 1), Path: path, SizeBytes: size, Uploaded: uploaded, CreatedAt: "2026-12-31 00:00:00"}
	f.backups = append([]repositories.Backup{b}, f.backups...)
	return b, nil
}
func (f *fakeBackupRepo) List(context.Context) ([]repositories.Backup, error) { return f.backups, nil }
func (f *fakeBackupRepo) Delete(_ context.Context, id int64) error {
	f.deleted = append(f.deleted, id)
	for i, b := range f.backups {
		if b.ID == id {
			f.backups = append(f.backups[:i], f.backups[i+1:]...)
			return nil
		}
	}
	return repositories.ErrNotFound
}
func (f *fakeBackupRepo) SnapshotDatabase(_ context.Context, dest string) error {
	f.snapshot = true
	return os.WriteFile(dest, []byte("DB"), 0o600)
}

type fakeBackupData struct {
	settings map[string]string
	addons   []repositories.Addon
	project  repositories.Project
	env      repositories.Environment
}

func (f *fakeBackupData) AllAddons(context.Context) ([]repositories.Addon, error) {
	return f.addons, nil
}
func (f *fakeBackupData) ProjectByID(context.Context, int64) (repositories.Project, error) {
	return f.project, nil
}
func (f *fakeBackupData) EnvironmentByID(context.Context, int64) (repositories.Environment, error) {
	return f.env, nil
}
func (f *fakeBackupData) Setting(_ context.Context, key string) (string, error) {
	if v, ok := f.settings[key]; ok {
		return v, nil
	}
	return "", errors.New("missing")
}

func TestBackupServiceCreateRequiresDataDir(t *testing.T) {
	svc := NewBackupManagementService(Dependencies{Repository: &fakeBackupRepo{}})
	if _, _, err := svc.Create(context.Background(), false); !errors.Is(err, ErrNoDataDir) {
		t.Fatalf("error = %v, want ErrNoDataDir", err)
	}
}

func TestBackupServiceCreatePruneAndSchedule(t *testing.T) {
	dataDir := t.TempDir()
	old := filepath.Join(dataDir, "old.tar.gz")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := &fakeBackupRepo{backups: []repositories.Backup{{ID: 1, Path: old, CreatedAt: "2026-12-30 00:00:00"}}}
	data := &fakeBackupData{settings: map[string]string{"backup_keep": "1", "backup_schedule": "daily"}}
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	svc := NewBackupManagementService(Dependencies{Repository: repo, Data: data, DataDir: dataDir, Now: func() time.Time { return now }})
	due, err := svc.ScheduledDue(context.Background())
	if err != nil || !due {
		t.Fatalf("due = %v err=%v", due, err)
	}
	b, warnings, err := svc.Create(context.Background(), false)
	if err != nil || len(warnings) != 0 || !repo.snapshot || b.SizeBytes == 0 {
		t.Fatalf("create = %+v warnings=%v err=%v", b, warnings, err)
	}
	due, err = svc.ScheduledDue(context.Background())
	if err != nil || due {
		t.Fatalf("due after fresh backup = %v err=%v", due, err)
	}
	removed, err := svc.Prune(context.Background())
	if err != nil || removed != 1 || len(repo.deleted) != 1 || repo.deleted[0] != 1 {
		t.Fatalf("prune removed=%d deleted=%v err=%v", removed, repo.deleted, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old backup file still exists: %v", err)
	}
}

func TestBackupServiceRestoreUnsupportedAndAddonNamespace(t *testing.T) {
	data := &fakeBackupData{project: repositories.Project{Name: "proj", Namespace: "luncur-proj"}}
	svc := NewBackupManagementService(Dependencies{Repository: &fakeBackupRepo{}, Data: data})
	if ns, err := svc.AddonNamespace(context.Background(), repositories.Addon{ProjectID: 1}); err != nil || ns != "luncur-proj" {
		t.Fatalf("namespace = %q, %v", ns, err)
	}
	if err := svc.RestoreAddon(context.Background(), repositories.Addon{Type: "minio"}, []byte("x")); !errors.Is(err, ErrRestoreUnsupported) {
		t.Fatalf("unsupported restore = %v", err)
	}
}

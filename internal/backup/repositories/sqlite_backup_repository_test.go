package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openBackupRepo(t *testing.T) (*repositories.SQLiteBackupRepository, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return repositories.NewSQLiteBackupRepository(st.DB()), st
}

func TestSQLiteBackupRowsAndSnapshot(t *testing.T) {
	repo, st := openBackupRepo(t)
	ctx := context.Background()
	b1, err := repo.Create(ctx, "backups/a.tar.gz", 100, false)
	if err != nil || b1.ID == 0 || b1.Uploaded {
		t.Fatalf("create b1 = %+v, %v", b1, err)
	}
	b2, err := repo.Create(ctx, "backups/b.tar.gz", 200, true)
	if err != nil {
		t.Fatal(err)
	}
	list, err := repo.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != b2.ID || list[0].Path != "backups/b.tar.gz" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := repo.Delete(ctx, b1.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, b1.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
	dest := filepath.Join(t.TempDir(), "snap.db")
	if err := repo.SnapshotDatabase(ctx, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`CREATE TABLE marker (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := repo.SnapshotDatabase(ctx, filepath.Join(t.TempDir(), "snap2.db")); err != nil {
		t.Fatalf("second snapshot = %v", err)
	}
}

package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/sshkeys/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openSSHKeyRepo(t *testing.T) (*repositories.SQLiteSSHKeyRepository, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return repositories.NewSQLiteSSHKeyRepository(st.DB()), st
}

func TestSQLiteSSHKeyRoundTrip(t *testing.T) {
	repo, st := openSSHKeyRepo(t)
	u, err := st.CreateUser("dev@example.com", "password123", "member")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	k, err := repo.Create(ctx, u.ID, "laptop", "ssh-ed25519 AAAA", "SHA256:fp")
	if err != nil {
		t.Fatal(err)
	}
	if k.ID == 0 || k.Fingerprint != "SHA256:fp" {
		t.Fatalf("created = %+v", k)
	}
	owner, err := repo.UserByFingerprint(ctx, "SHA256:fp")
	if err != nil || owner.ID != u.ID || owner.Email != u.Email || owner.Role != "member" {
		t.Fatalf("owner = %+v, %v", owner, err)
	}
	list, err := repo.List(ctx, u.ID)
	if err != nil || len(list) != 1 || list[0].Name != "laptop" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if _, err := repo.Create(ctx, u.ID, "again", "ssh-ed25519 AAAA", "SHA256:fp"); !errors.Is(err, repositories.ErrDuplicate) {
		t.Fatalf("duplicate error = %v", err)
	}
	if err := repo.Delete(ctx, u.ID+1, k.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("foreign delete error = %v", err)
	}
	if err := repo.Delete(ctx, u.ID, k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UserByFingerprint(ctx, "SHA256:fp"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("deleted fingerprint error = %v", err)
	}
}

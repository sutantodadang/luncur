package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/tokens/repositories"
)

func openTokenRepo(t *testing.T) (*repositories.SQLiteTokenRepository, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return repositories.NewSQLiteTokenRepository(st.DB()), st
}

func TestSQLiteTokenLifecycle(t *testing.T) {
	repo, st := openTokenRepo(t)
	ctx := context.Background()
	u, err := st.CreateUser("t@b.co", "pw123456", "member")
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateUser("other@b.co", "pw123456", "member")
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Now().UTC().Add(90 * 24 * time.Hour)
	if err := repo.Create(ctx, u.ID, "hash-a", "laptop", exp); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, u.ID, "hash-b", "ci", exp); err != nil {
		t.Fatal(err)
	}
	owner, err := repo.UserForHash(ctx, "hash-a")
	if err != nil || owner.ID != u.ID || owner.Email != u.Email || owner.Role != "member" {
		t.Fatalf("owner = %+v, %v", owner, err)
	}
	if _, err := repo.UserForHash(ctx, "missing"); !errors.Is(err, repositories.ErrAuthFailed) {
		t.Fatalf("missing hash error = %v", err)
	}
	list, err := repo.List(ctx, u.ID)
	if err != nil || len(list) != 2 || list[0].Name != "ci" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := repo.Revoke(ctx, other.ID, list[0].ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("foreign revoke error = %v", err)
	}
	if err := repo.Revoke(ctx, u.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := repo.List(ctx, u.ID); len(left) != 1 {
		t.Fatalf("tokens after revoke = %+v", left)
	}
	expired := time.Now().UTC().Add(-time.Hour)
	if err := repo.Create(ctx, u.ID, "hash-exp", "expired", expired); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UserForHash(ctx, "hash-exp"); !errors.Is(err, repositories.ErrAuthFailed) {
		t.Fatalf("expired token error = %v", err)
	}
}

package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/invites/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openInviteRepo(t *testing.T) (*repositories.SQLiteInviteRepository, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return repositories.NewSQLiteInviteRepository(st.DB()), st
}

func TestSQLiteInviteLifecycle(t *testing.T) {
	repo, st := openInviteRepo(t)
	ctx := context.Background()
	u, err := st.CreateUser("admin@example.com", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Now().UTC().Add(7 * 24 * time.Hour)
	inv, err := repo.Create(ctx, "tok123", "member", u.ID, exp)
	if err != nil || inv.Token != "tok123" || inv.Role != "member" || inv.CreatedBy != u.ID {
		t.Fatalf("create = %+v, %v", inv, err)
	}
	got, err := repo.GetValid(ctx, "tok123")
	if err != nil || got.Role != "member" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := repo.GetValid(ctx, "nope"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	list, err := repo.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := repo.MarkUsed(ctx, "tok123", 55); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetValid(ctx, "tok123"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("used invite = %v", err)
	}
	if err := repo.MarkUsed(ctx, "tok123", 55); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("double use = %v", err)
	}
	expired, err := repo.Create(ctx, "tok456", "member", u.ID, time.Now().UTC().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_ = expired
	if _, err := repo.GetValid(ctx, "tok456"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("expired invite = %v", err)
	}
	if err := repo.Revoke(ctx, "tok456"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Revoke(ctx, "tok456"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second revoke = %v", err)
	}
}

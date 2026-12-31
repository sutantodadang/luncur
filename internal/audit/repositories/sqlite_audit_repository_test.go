package repositories_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/audit/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openAuditStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestSQLiteAuditAppendListRoundTrip(t *testing.T) {
	repo := repositories.NewSQLiteAuditRepository(openAuditStore(t).DB())
	ctx := context.Background()
	if err := repo.Append(ctx, "a@b.co", "POST /v1/projects", "/v1/projects"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Append(ctx, "b@b.co", "DELETE /v1/apps/{app}", "/v1/apps/1"); err != nil {
		t.Fatal(err)
	}
	list, err := repo.List(ctx, repositories.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	if list[0].UserEmail != "b@b.co" || list[1].UserEmail != "a@b.co" {
		t.Fatalf("order = %+v", list)
	}
}

func TestSQLiteAuditFiltersPagingAndCap(t *testing.T) {
	repo := repositories.NewSQLiteAuditRepository(openAuditStore(t).DB())
	ctx := context.Background()
	if err := repo.Append(ctx, "a@b.co", "POST /v1/projects", "/v1/projects"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Append(ctx, "a@b.co", "DELETE /v1/apps/{app}", "/v1/apps/1"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Append(ctx, "b@b.co", "act2", "t2"); err != nil {
		t.Fatal(err)
	}
	userList, err := repo.List(ctx, repositories.Query{User: "a@b.co"})
	if err != nil || len(userList) != 2 {
		t.Fatalf("user filter = %+v, %v", userList, err)
	}
	containsList, err := repo.List(ctx, repositories.Query{Contains: "apps"})
	if err != nil || len(containsList) != 1 || containsList[0].Action != "DELETE /v1/apps/{app}" {
		t.Fatalf("contains filter = %+v, %v", containsList, err)
	}
	page, err := repo.List(ctx, repositories.Query{Limit: 1, Offset: 1})
	if err != nil || len(page) != 1 || page[0].UserEmail != "a@b.co" {
		t.Fatalf("page = %+v, %v", page, err)
	}
	all, err := repo.List(ctx, repositories.Query{Limit: 500})
	if err != nil || len(all) != 3 {
		t.Fatalf("cap = %+v, %v", all, err)
	}
}

func TestSQLiteAuditPrune(t *testing.T) {
	st := openAuditStore(t)
	repo := repositories.NewSQLiteAuditRepository(st.DB())
	ctx := context.Background()
	if _, err := st.DB().Exec(
		`INSERT INTO audit_log (created_at, user_email, action, target) VALUES (datetime('now', '-100 days'), 'old@b.co', 'act', 't')`,
	); err != nil {
		t.Fatal(err)
	}
	if err := repo.Append(ctx, "new@b.co", "act", "t"); err != nil {
		t.Fatal(err)
	}
	before, err := repo.List(ctx, repositories.Query{User: "old@b.co"})
	if err != nil || len(before) != 1 {
		t.Fatalf("seed = %+v, %v", before, err)
	}
	n, err := repo.Prune(ctx, time.Now().UTC().AddDate(0, 0, -90))
	if err != nil || n != 1 {
		t.Fatalf("pruned = %d, %v", n, err)
	}
	list, err := repo.List(ctx, repositories.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].UserEmail != "new@b.co" {
		t.Fatalf("list after prune = %+v", list)
	}
}

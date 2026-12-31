package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/volume/repositories"
)

func openTest(t *testing.T) (*store.Store, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p, err := st.CreateProject("shop")
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateApp(p.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	return st, a.ID
}

func TestSQLiteRepositoryLifecycle(t *testing.T) {
	st, appID := openTest(t)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	id, err := repo.Insert(ctx, appID, "zeta", "/zeta", 5)
	if err != nil || id == 0 {
		t.Fatalf("insert = %d, %v", id, err)
	}
	if _, err := repo.Insert(ctx, appID, "alpha", "/alpha", 10); err != nil {
		t.Fatal(err)
	}
	// Unique (app_id, name) and (app_id, path) constraints stay enforced.
	if _, err := repo.Insert(ctx, appID, "zeta", "/other", 5); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if _, err := repo.Insert(ctx, appID, "other", "/zeta", 5); err == nil {
		t.Fatal("duplicate path accepted")
	}

	list, err := repo.ListByApp(ctx, appID)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Name != "alpha" || list[1].Name != "zeta" {
		t.Fatalf("list not ordered by name: %+v", list)
	}
	if list[1].ID != id || list[1].AppID != appID || list[1].Path != "/zeta" || list[1].SizeGB != 5 || list[1].CreatedAt == "" {
		t.Fatalf("scan = %+v", list[1])
	}

	createdAt := list[1].CreatedAt
	if err := repo.Update(ctx, appID, "zeta", "/moved", 20); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListByApp(ctx, appID)
	if err != nil {
		t.Fatal(err)
	}
	got := list[1]
	if got.ID != id || got.Name != "zeta" || got.Path != "/moved" || got.SizeGB != 20 || got.CreatedAt != createdAt {
		t.Fatalf("after update = %+v", got)
	}

	if err := repo.Delete(ctx, appID, "zeta"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, appID, "zeta"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestSQLiteRepositoryScopesByAppAndCascades(t *testing.T) {
	st, appID := openTest(t)
	p, err := st.CreateProject("other")
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateApp(p.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	if _, err := repo.Insert(ctx, appID, "data", "/data", 5); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Insert(ctx, a.ID, "data", "/data", 5); err != nil {
		t.Fatalf("same name/path on another app rejected: %v", err)
	}
	list, err := repo.ListByApp(ctx, appID)
	if err != nil || len(list) != 1 || list[0].AppID != appID {
		t.Fatalf("list scoped = %+v, %v", list, err)
	}
	if err := repo.Delete(ctx, appID, "missing"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("delete missing = %v, want ErrNotFound", err)
	}

	if err := st.DeleteApp(appID); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListByApp(ctx, appID)
	if err != nil || len(list) != 0 {
		t.Fatalf("volumes survived app delete: %+v, %v", list, err)
	}
}

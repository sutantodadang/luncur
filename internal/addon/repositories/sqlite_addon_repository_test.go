package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/addon/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openTest(t *testing.T) (*store.Store, int64, int64) {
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
	return st, p.ID, a.ID
}

func TestSQLiteRepositoryLifecycle(t *testing.T) {
	st, projectID, appID := openTest(t)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	ad, err := repo.Create(ctx, projectID, "postgres", "db1", "16", 2, []byte("sealed"))
	if err != nil {
		t.Fatal(err)
	}
	if ad.ID == 0 || ad.Type != "postgres" || ad.Name != "db1" || ad.Version != "16" || ad.SizeGB != 2 || string(ad.CredsEnc) != "sealed" || ad.CreatedAt == "" {
		t.Fatalf("created addon = %+v", ad)
	}
	if _, err := repo.Create(ctx, projectID, "postgres", "db1", "16", 1, nil); !errors.Is(err, repositories.ErrDuplicate) {
		t.Fatalf("duplicate create = %v, want ErrDuplicate", err)
	}

	got, err := repo.Get(ctx, projectID, "db1")
	if err != nil || got.ID != ad.ID {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := repo.Get(ctx, projectID, "missing"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("missing get = %v, want ErrNotFound", err)
	}

	// Attachments enforce uniqueness and can be listed from both sides.
	if err := repo.Attach(ctx, ad.ID, appID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Attach(ctx, ad.ID, appID); !errors.Is(err, repositories.ErrAlreadyAttached) {
		t.Fatalf("duplicate attach = %v, want ErrAlreadyAttached", err)
	}
	forApp, err := repo.ListForApp(ctx, appID)
	if err != nil || len(forApp) != 1 || forApp[0].ID != ad.ID {
		t.Fatalf("list for app = %+v, %v", forApp, err)
	}
	ids, err := repo.AppIDsForAddon(ctx, ad.ID)
	if err != nil || len(ids) != 1 || ids[0] != appID {
		t.Fatalf("app ids = %v, %v", ids, err)
	}

	// Environment scoping, version updates and missing-row errors.
	if err := repo.SetEnvironmentID(ctx, ad.ID, 7); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetVersion(ctx, ad.ID, "17"); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Get(ctx, projectID, "db1")
	if err != nil || got.EnvironmentID != 7 || got.Version != "17" {
		t.Fatalf("updated addon = %+v, %v", got, err)
	}
	envAddons, err := repo.ListForEnv(ctx, 7)
	if err != nil || len(envAddons) != 1 || envAddons[0].ID != ad.ID {
		t.Fatalf("list for env = %+v, %v", envAddons, err)
	}
	if err := repo.SetEnvironmentID(ctx, ad.ID, 8); err != nil {
		t.Fatal(err)
	}
	if list, err := repo.ListForEnv(ctx, 7); err != nil || len(list) != 0 {
		t.Fatalf("old env still lists addon: %+v, %v", list, err)
	}
	if err := repo.SetEnvironmentID(ctx, 9999, 1); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("missing env update = %v, want ErrNotFound", err)
	}
	if err := repo.SetVersion(ctx, 9999, "17"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("missing version update = %v, want ErrNotFound", err)
	}

	// Project scoping and ordering.
	other, err := st.CreateProject("other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, other.ID, "redis", "cache", "7", 1, nil); err != nil {
		t.Fatal(err)
	}
	list, err := repo.List(ctx, projectID)
	if err != nil || len(list) != 1 || list[0].ID != ad.ID {
		t.Fatalf("project list = %+v, %v", list, err)
	}
	all, err := repo.All(ctx)
	if err != nil || len(all) != 2 || all[0].ID != ad.ID {
		t.Fatalf("all = %+v, %v", all, err)
	}

	if err := repo.Detach(ctx, ad.ID, appID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Detach(ctx, ad.ID, appID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second detach = %v, want ErrNotFound", err)
	}
	if err := repo.Delete(ctx, ad.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, ad.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

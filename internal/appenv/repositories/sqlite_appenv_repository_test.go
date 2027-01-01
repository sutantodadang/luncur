package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/appenv/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func seedApp(t *testing.T, st *store.Store) int64 {
	t.Helper()
	proj, err := st.CreateProject("shop")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedProjectEnvironments(proj.ID); err != nil {
		t.Fatal(err)
	}
	proj, err = st.GetProjectByID(proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	env, err := st.GetEnvironment(proj.ID, proj.DefaultEnv)
	if err != nil {
		t.Fatal(err)
	}
	app, err := st.CreateAppInEnv(env.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	return app.ID
}

func TestSQLiteAppEnvRepositoryRoundTrip(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	appID := seedApp(t, st)
	repo := repositories.NewSQLiteAppEnvRepository(st.DB())
	ctx := context.Background()

	if err := repo.SetEnv(ctx, appID, "DB_URL", []byte("sealed-1")); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetEnv(ctx, appID, "DB_URL", []byte("sealed-2")); err != nil {
		t.Fatal(err)
	}
	got, err := repo.ListEnv(ctx, appID)
	if err != nil || len(got) != 1 || string(got["DB_URL"]) != "sealed-2" {
		t.Fatalf("list = %v, %v", got, err)
	}

	if err := repo.ReplaceEnv(ctx, appID, map[string][]byte{
		"SHARED":   []byte("sealed-v2"),
		"NEW_ONLY": []byte("sealed-new"),
	}); err != nil {
		t.Fatal(err)
	}
	got, err = repo.ListEnv(ctx, appID)
	if err != nil || len(got) != 2 || string(got["SHARED"]) != "sealed-v2" || string(got["NEW_ONLY"]) != "sealed-new" {
		t.Fatalf("after replace = %v, %v", got, err)
	}
	if _, ok := got["DB_URL"]; ok {
		t.Fatal("DB_URL should have been deleted")
	}

	if err := repo.UnsetEnv(ctx, appID, "SHARED"); err != nil {
		t.Fatal(err)
	}
	if err := repo.UnsetEnv(ctx, appID, "SHARED"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second unset = %v, want ErrNotFound", err)
	}
	got, err = repo.ListEnv(ctx, appID)
	if err != nil || len(got) != 1 || string(got["NEW_ONLY"]) != "sealed-new" {
		t.Fatalf("final list = %v, %v", got, err)
	}
}

func TestSQLiteAppEnvRepositoryEmptyReplaceClears(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	appID := seedApp(t, st)
	repo := repositories.NewSQLiteAppEnvRepository(st.DB())
	ctx := context.Background()

	if err := repo.SetEnv(ctx, appID, "A", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReplaceEnv(ctx, appID, map[string][]byte{}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.ListEnv(ctx, appID)
	if err != nil || len(got) != 0 {
		t.Fatalf("list after empty replace = %v, %v", got, err)
	}
}

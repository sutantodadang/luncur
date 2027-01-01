package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/overrides/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func TestSQLiteOverridesRepositoryRoundTrip(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	proj, err := st.CreateProject("shop")
	if err != nil {
		t.Fatal(err)
	}
	app, err := st.CreateApp(proj.ID, "api", 3000, "web", "")
	if err != nil {
		t.Fatal(err)
	}

	repo := repositories.NewSQLiteOverridesRepository(st.DB())
	ctx := context.Background()

	empty, err := repo.ListOverrides(ctx, app.ID)
	if err != nil || len(empty) != 0 {
		t.Fatalf("initial overrides = %v, %v", empty, err)
	}
	if err := repo.SetOverride(ctx, app.ID, "Deployment", `{"a":1}`); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetOverride(ctx, app.ID, "Deployment", `{"a":2}`); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetOverride(ctx, app.ID, "Service", `{"b":1}`); err != nil {
		t.Fatal(err)
	}
	got, err := repo.ListOverrides(ctx, app.ID)
	if err != nil || got["Deployment"] != `{"a":2}` || got["Service"] != `{"b":1}` {
		t.Fatalf("overrides = %v, %v", got, err)
	}
	if err := repo.DeleteOverride(ctx, app.ID, "Deployment"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteOverride(ctx, app.ID, "Deployment"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
	got, err = repo.ListOverrides(ctx, app.ID)
	if err != nil || len(got) != 1 || got["Service"] != `{"b":1}` {
		t.Fatalf("after delete = %v, %v", got, err)
	}
}

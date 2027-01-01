package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/rollout/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openTest(t *testing.T) (*store.Store, int64, string) {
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
	d, err := st.CreateDeployment(a.ID, "deploying", "img:1", 0)
	if err != nil {
		t.Fatal(err)
	}
	return st, a.ID, d.ID
}

func TestSQLiteRepositoryLifecycle(t *testing.T) {
	st, appID, deployID := openTest(t)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	ro, err := repo.Create(ctx, deployID, appID, "canary")
	if err != nil {
		t.Fatal(err)
	}
	if ro.DeployID != deployID || ro.AppID != appID || ro.Strategy != "canary" || ro.Phase != "starting" || ro.Step != 0 || ro.Weight != 0 || ro.StepStartedAt == "" || ro.UpdatedAt == "" {
		t.Fatalf("created = %+v", ro)
	}

	if err := repo.AddProbe(ctx, deployID, true); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddProbe(ctx, deployID, false); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetStep(ctx, deployID, 1, 25); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, deployID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Step != 1 || got.Weight != 25 || got.Phase != "stepping" || got.ProbesOK != 0 || got.ProbesTotal != 0 {
		t.Fatalf("after step = %+v", got)
	}
	if err := repo.AddProbe(ctx, deployID, true); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Get(ctx, deployID)
	if err != nil || got.ProbesOK != 1 || got.ProbesTotal != 1 {
		t.Fatalf("after probe = %+v, %v", got, err)
	}

	if err := repo.SetPhase(ctx, deployID, "promoting", "first"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetPhase(ctx, deployID, "done", ""); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Get(ctx, deployID)
	if err != nil || got.Phase != "done" || got.Note != "first" {
		t.Fatalf("after phase = %+v, %v", got, err)
	}
}

func TestSQLiteRepositoryActiveAndRequestPhase(t *testing.T) {
	st, appID, deployID := openTest(t)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	if _, err := repo.Get(ctx, "missing"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("get missing = %v, want ErrNotFound", err)
	}
	if _, err := repo.Active(ctx, appID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("active missing = %v, want ErrNotFound", err)
	}

	if _, err := repo.Create(ctx, deployID, appID, "bluegreen"); err != nil {
		t.Fatal(err)
	}
	active, err := repo.Active(ctx, appID)
	if err != nil || active.DeployID != deployID {
		t.Fatalf("active = %+v, %v", active, err)
	}

	ok, err := repo.RequestPhase(ctx, deployID, "promote-requested")
	if err != nil || !ok {
		t.Fatalf("request promote = %v, %v, want true", ok, err)
	}
	if ok, err := repo.RequestPhase(ctx, deployID, "abort-requested"); err != nil || ok {
		t.Fatalf("request abort while promote-requested = %v, %v, want false", ok, err)
	}
	if err := repo.SetPhase(ctx, deployID, "done", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Active(ctx, appID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("active after done = %v, want ErrNotFound", err)
	}
}

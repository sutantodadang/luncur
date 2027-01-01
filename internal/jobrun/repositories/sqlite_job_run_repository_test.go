package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/jobrun/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openTest(t *testing.T) (*store.Store, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p, err := st.CreateProject("mlp")
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateApp(p.ID, "train", 0, "job", "")
	if err != nil {
		t.Fatal(err)
	}
	return st, a.ID
}

func TestSQLiteRepositoryLifecycle(t *testing.T) {
	st, appID := openTest(t)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	run, err := repo.Create(ctx, appID, 2, "torch")
	if err != nil {
		t.Fatal(err)
	}
	if run.ID == 0 || run.AppID != appID || run.Status != "running" || run.Nodes != 2 || run.Framework != "torch" || run.StartedAt == "" {
		t.Fatalf("created = %+v", run)
	}
	if run.ExitCode.Valid || run.FinishedAt.Valid {
		t.Fatalf("new run must not be finished: %+v", run)
	}

	code := int64(3)
	if err := repo.Finish(ctx, run.ID, "failed", &code); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" || !got.ExitCode.Valid || got.ExitCode.Int64 != 3 || !got.FinishedAt.Valid {
		t.Fatalf("finished = %+v", got)
	}

	run2, err := repo.Create(ctx, appID, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Finish(ctx, run2.ID, "succeeded", nil); err != nil {
		t.Fatal(err)
	}
	got2, err := repo.Get(ctx, run2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Status != "succeeded" || got2.ExitCode.Valid {
		t.Fatalf("run2 = %+v", got2)
	}

	list, err := repo.List(ctx, appID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != run2.ID || list[1].ID != run.ID {
		t.Fatalf("list = %+v", list)
	}
	running, err := repo.Running(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(running) != 0 {
		t.Fatalf("running = %+v", running)
	}
}

func TestSQLiteRepositoryRunningOrderAndNotFound(t *testing.T) {
	st, appID := openTest(t)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	r1, err := repo.Create(ctx, appID, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := repo.Create(ctx, appID, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	running, err := repo.Running(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(running) != 2 || running[0].ID != r1.ID || running[1].ID != r2.ID {
		t.Fatalf("running order = %+v", running)
	}

	if _, err := repo.Get(ctx, 99999); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("get missing = %v, want ErrNotFound", err)
	}
	if err := repo.Finish(ctx, 99999, "failed", nil); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("finish missing = %v, want ErrNotFound", err)
	}
}

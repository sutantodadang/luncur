package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/sweep/repositories"
)

func openSweepTest(t *testing.T) (*store.Store, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "sweeps.db"))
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
	st, appID := openSweepTest(t)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	sw := repositories.Sweep{
		AppID: appID, Metric: "val_loss", Direction: "min",
		MaxTrials: 2, Parallel: 2, EarlyStop: true, Nodes: 2, Seed: 7,
	}
	params := []string{`{"lr":"0.1"}`, `{"lr":"0.01"}`}
	got, trials, err := repo.Create(ctx, sw, "sw1", []string{"tr1", "tr2"}, params)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "sw1" || got.Status != "running" || !got.EarlyStop || got.Nodes != 2 || got.Seed != 7 || got.CreatedAt == "" {
		t.Fatalf("created sweep = %+v", got)
	}
	if len(trials) != 2 || trials[0].ID != "tr1" || trials[1].ID != "tr2" ||
		trials[0].ParamsJSON != params[0] || trials[1].ParamsJSON != params[1] {
		t.Fatalf("created trials = %+v", trials)
	}
	for _, tr := range trials {
		if tr.State != "pending" || tr.SweepID != "sw1" || tr.RunID.Valid || tr.MetricValue.Valid || tr.MetricStep.Valid {
			t.Fatalf("new trial = %+v", tr)
		}
	}

	// Launch and finish one trial with a real job_runs row (FK enforced).
	run, err := st.CreateJobRun(appID, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkTrialLaunched(ctx, "tr1", run.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkTrialLaunched(ctx, "tr1", run.ID); err == nil || err.Error() != "trial not pending" {
		t.Fatalf("relaunch running trial err = %v", err)
	}
	if err := repo.MarkTrialLaunched(ctx, "nope", run.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("missing trial err = %v, want ErrNotFound", err)
	}
	if err := repo.FinishTrial(ctx, "tr2", "done", nil, nil); err == nil || err.Error() != "trial not running" {
		t.Fatalf("finish pending trial err = %v", err)
	}
	val := 0.42
	step := int64(100)
	if err := repo.FinishTrial(ctx, "tr1", "done", &val, &step); err != nil {
		t.Fatal(err)
	}
	if err := repo.FinishTrial(ctx, "tr1", "done", &val, &step); err == nil || err.Error() != "trial not running" {
		t.Fatalf("finish finished trial err = %v", err)
	}

	if err := repo.SetWarning(ctx, "sw1", "mlflow degraded"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetWarning(ctx, "nope", "x"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("set warning missing = %v, want ErrNotFound", err)
	}

	if err := repo.Finish(ctx, "sw1", "done"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Finish(ctx, "sw1", "stopped"); !errors.Is(err, repositories.ErrAlreadyFinished) {
		t.Fatalf("second finish = %v, want ErrAlreadyFinished", err)
	}
	if err := repo.Finish(ctx, "nope", "done"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("finish missing = %v, want ErrNotFound", err)
	}

	list, err := repo.List(ctx, appID)
	if err != nil || len(list) != 1 || list[0].ID != "sw1" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	active, err := repo.Active(ctx)
	if err != nil || len(active) != 0 {
		t.Fatalf("active = %+v, %v", active, err)
	}
	got, err = repo.Get(ctx, "sw1")
	if err != nil || got.Status != "done" || got.Warning != "mlflow degraded" {
		t.Fatalf("get finished = %+v, %v", got, err)
	}
	if _, err := repo.Get(ctx, "nope"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("get missing = %v, want ErrNotFound", err)
	}
	trials, err = repo.ListTrials(ctx, "sw1")
	if err != nil || len(trials) != 2 || trials[0].ID != "tr1" || trials[1].ID != "tr2" {
		t.Fatalf("list trials = %+v, %v", trials, err)
	}
	if trials[0].State != "done" || !trials[0].RunID.Valid || trials[0].RunID.Int64 != run.ID ||
		!trials[0].MetricValue.Valid || trials[0].MetricValue.Float64 != 0.42 ||
		!trials[0].MetricStep.Valid || trials[0].MetricStep.Int64 != 100 {
		t.Fatalf("finished trial = %+v", trials[0])
	}
}

func TestSQLiteRepositoryPendingFailedAndOrdering(t *testing.T) {
	st, appID := openSweepTest(t)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	// Pending -> failed is allowed so an unlaunchable trial does not retry forever.
	_, trials, err := repo.Create(ctx, repositories.Sweep{
		AppID: appID, Metric: "loss", Direction: "min", MaxTrials: 1, Parallel: 1, Nodes: 1,
	}, "sw1", []string{"tr1"}, []string{`{}`})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.FinishTrial(ctx, trials[0].ID, "failed", nil, nil); err != nil {
		t.Fatalf("pending -> failed: %v", err)
	}
	if err := repo.FinishTrial(ctx, "nope", "failed", nil, nil); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("finish missing trial = %v, want ErrNotFound", err)
	}

	for i, id := range []string{"sw2", "sw3"} {
		if _, _, err := repo.Create(ctx, repositories.Sweep{
			AppID: appID, Metric: "loss", Direction: "min", MaxTrials: 1, Parallel: 1, Nodes: 1,
		}, id, []string{"t" + string(rune('a'+i))}, []string{`{}`}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.List(ctx, appID)
	if err != nil || len(list) != 3 || list[0].ID != "sw3" || list[1].ID != "sw2" || list[2].ID != "sw1" {
		t.Fatalf("list order = %+v, %v", list, err)
	}
	active, err := repo.Active(ctx)
	if err != nil || len(active) != 3 {
		t.Fatalf("active = %+v, %v", active, err)
	}
}

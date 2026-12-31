package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/sweep/repositories"
)

type fakeRepo struct {
	createCalled bool
	createdSweep repositories.Sweep
	createdID    string
	trialIDs     []string
	trialParams  []string

	createSweep  repositories.Sweep
	createTrials []repositories.SweepTrial
	createErr    error

	gotSweep    repositories.Sweep
	gotTrials   []repositories.SweepTrial
	listSweeps  []repositories.Sweep
	listTrials  []repositories.SweepTrial
	err         error
	finishID    string
	finishState string
	warningID   string
	warning     string
	launchID    string
	launchRunID int64
	finishTrial string
	finishVal   *float64
	finishStep  *int64
}

func (f *fakeRepo) Create(_ context.Context, sw repositories.Sweep, id string, ids, params []string) (repositories.Sweep, []repositories.SweepTrial, error) {
	f.createCalled = true
	f.createdSweep, f.createdID, f.trialIDs, f.trialParams = sw, id, ids, params
	return f.createSweep, f.createTrials, f.createErr
}

func (f *fakeRepo) Get(_ context.Context, _ string) (repositories.Sweep, error) {
	return f.gotSweep, f.err
}

func (f *fakeRepo) List(_ context.Context, _ int64) ([]repositories.Sweep, error) {
	return f.listSweeps, f.err
}

func (f *fakeRepo) Active(_ context.Context) ([]repositories.Sweep, error) {
	return f.listSweeps, f.err
}

func (f *fakeRepo) Finish(_ context.Context, id, status string) error {
	f.finishID, f.finishState = id, status
	return f.err
}

func (f *fakeRepo) SetWarning(_ context.Context, id, warning string) error {
	f.warningID, f.warning = id, warning
	return f.err
}

func (f *fakeRepo) ListTrials(_ context.Context, _ string) ([]repositories.SweepTrial, error) {
	return f.listTrials, f.err
}

func (f *fakeRepo) MarkTrialLaunched(_ context.Context, trialID string, runID int64) error {
	f.launchID, f.launchRunID = trialID, runID
	return f.err
}

func (f *fakeRepo) FinishTrial(_ context.Context, trialID, state string, value *float64, step *int64) error {
	f.finishTrial, f.finishVal, f.finishStep = state, value, step
	if state != "" {
		f.finishID = trialID
	}
	return f.err
}

func seqIDs(ids ...string) func() string {
	i := 0
	return func() string {
		id := ids[i]
		i++
		return id
	}
}

func TestCreateValidationErrorsDoNotTouchRepo(t *testing.T) {
	base := repositories.Sweep{AppID: 1, Metric: "loss", Direction: "min", MaxTrials: 1, Parallel: 1}
	cases := []struct {
		name   string
		mutate func(*repositories.Sweep)
		params []string
		want   string
	}{
		{"bad direction", func(s *repositories.Sweep) { s.Direction = "sideways" }, []string{`{}`}, `direction must be min or max, got "sideways"`},
		{"zero max trials", func(s *repositories.Sweep) { s.MaxTrials = 0 }, []string{`{}`}, "max_trials must be >= 1, got 0"},
		{"zero parallel", func(s *repositories.Sweep) { s.Parallel = 0 }, []string{`{}`}, "parallel must be >= 1, got 0"},
		{"no trials", func(s *repositories.Sweep) {}, nil, "at least one trial is required"},
	}
	for _, c := range cases {
		repo := &fakeRepo{}
		sw := base
		c.mutate(&sw)
		_, _, err := NewService(repo, seqIDs("unused")).Create(context.Background(), sw, c.params)
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%s: want *ValidationError, got %T: %v", c.name, err, err)
		}
		if err.Error() != c.want {
			t.Fatalf("%s: err = %q, want %q", c.name, err, c.want)
		}
		if repo.createCalled {
			t.Fatalf("%s: repo called despite validation error", c.name)
		}
	}
}

func TestCreateDefaultsNodesAndGeneratesIDs(t *testing.T) {
	repo := &fakeRepo{
		createSweep:  repositories.Sweep{ID: "sw1", Status: "running"},
		createTrials: []repositories.SweepTrial{{ID: "tr1"}, {ID: "tr2"}},
	}
	svc := NewService(repo, seqIDs("sw1", "tr1", "tr2"))
	params := []string{`{"lr":"0.1"}`, `{"lr":"0.01"}`}
	got, trials, err := svc.Create(context.Background(), repositories.Sweep{
		AppID: 7, Metric: "loss", Direction: "min", MaxTrials: 2, Parallel: 2, Nodes: 0,
	}, params)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "sw1" || len(trials) != 2 {
		t.Fatalf("got = %+v, trials = %+v", got, trials)
	}
	if repo.createdSweep.Nodes != 1 {
		t.Fatalf("nodes = %d, want defaulted to 1", repo.createdSweep.Nodes)
	}
	if repo.createdID != "sw1" || len(repo.trialIDs) != 2 || repo.trialIDs[0] != "tr1" || repo.trialIDs[1] != "tr2" {
		t.Fatalf("ids = %q %v", repo.createdID, repo.trialIDs)
	}
	if len(repo.trialParams) != 2 || repo.trialParams[0] != params[0] || repo.trialParams[1] != params[1] {
		t.Fatalf("params = %v", repo.trialParams)
	}
}

func TestCreatePreservesExplicitNodesAndPropagatesError(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeRepo{createErr: boom}
	_, _, err := NewService(repo, seqIDs("sw1", "tr1")).Create(context.Background(), repositories.Sweep{
		Direction: "max", MaxTrials: 1, Parallel: 1, Nodes: 3,
	}, []string{`{}`})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if repo.createdSweep.Nodes != 3 {
		t.Fatalf("nodes = %d, want 3", repo.createdSweep.Nodes)
	}
}

func TestFinishValidatesStatus(t *testing.T) {
	repo := &fakeRepo{}
	if err := NewService(repo, seqIDs()).Finish(context.Background(), "sw1", "running"); err == nil || err.Error() != "finish status must be done, stopped, or failed" {
		t.Fatalf("invalid finish err = %v", err)
	}
	if repo.finishID != "" {
		t.Fatal("repo.Finish called on invalid status")
	}
	for _, status := range []string{"done", "stopped", "failed"} {
		if err := NewService(repo, seqIDs()).Finish(context.Background(), "sw1", status); err != nil {
			t.Fatalf("finish %q: %v", status, err)
		}
		if repo.finishID != "sw1" || repo.finishState != status {
			t.Fatalf("finish args = %q %q", repo.finishID, repo.finishState)
		}
	}
}

func TestFinishTrialValidatesState(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewService(repo, seqIDs())
	if err := svc.FinishTrial(context.Background(), "tr1", "pending", nil, nil); err == nil || err.Error() != "finish state must be done, failed, or pruned" {
		t.Fatalf("invalid state err = %v", err)
	}
	if repo.finishTrial != "" {
		t.Fatal("repo.FinishTrial called on invalid state")
	}
	v := 0.5
	st := int64(10)
	if err := svc.FinishTrial(context.Background(), "tr1", "done", &v, &st); err != nil {
		t.Fatalf("finish trial: %v", err)
	}
	if repo.finishID != "tr1" || repo.finishTrial != "done" || *repo.finishVal != v || *repo.finishStep != st {
		t.Fatalf("finish trial args = %q %q %v %v", repo.finishID, repo.finishTrial, repo.finishVal, repo.finishStep)
	}
}

func TestDelegationAndErrorPropagation(t *testing.T) {
	boom := errors.New("boom")
	ctx := context.Background()
	repo := &fakeRepo{err: boom, gotSweep: repositories.Sweep{ID: "sw1"}, listSweeps: []repositories.Sweep{{ID: "sw1"}}}
	svc := NewService(repo, seqIDs())

	if _, err := svc.Get(ctx, "sw1"); !errors.Is(err, boom) {
		t.Fatalf("get err = %v", err)
	}
	if list, err := svc.List(ctx, 1); len(list) != 1 || !errors.Is(err, boom) {
		t.Fatalf("list = %v, %v", list, err)
	}
	if list, err := svc.Active(ctx); len(list) != 1 || !errors.Is(err, boom) {
		t.Fatalf("active = %v, %v", list, err)
	}
	if err := svc.SetWarning(ctx, "sw1", "warn"); !errors.Is(err, boom) {
		t.Fatalf("warning err = %v", err)
	}
	if repo.warningID != "sw1" || repo.warning != "warn" {
		t.Fatalf("warning args = %q %q", repo.warningID, repo.warning)
	}
	if _, err := svc.ListTrials(ctx, "sw1"); !errors.Is(err, boom) {
		t.Fatalf("list trials err = %v", err)
	}
	if err := svc.MarkTrialLaunched(ctx, "tr1", 9); !errors.Is(err, boom) {
		t.Fatalf("launch err = %v", err)
	}
	if repo.launchID != "tr1" || repo.launchRunID != 9 {
		t.Fatalf("launch args = %q %d", repo.launchID, repo.launchRunID)
	}
}

func TestValidationErrorMessageFormatting(t *testing.T) {
	var err error = validationErrorf("bad %s", "x")
	if !strings.Contains(err.Error(), "bad x") {
		t.Fatalf("message = %q", err.Error())
	}
}

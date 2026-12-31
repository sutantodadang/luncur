package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/rollout/repositories"
)

type fakeRepo struct {
	createDeployID string
	createAppID    int64
	createStrategy string
	createErr      error

	gotDeployID string
	getErr      error

	activeAppID int64
	active      repositories.Rollout
	activeErr   error

	setStepID     string
	setStepStep   int
	setStepWeight int
	setStepErr    error

	setPhaseID    string
	setPhasePhase string
	setPhaseNote  string
	setPhaseErr   error

	requestID    string
	requestPhase string
	requestOK    bool
	requestErr   error

	probeID  string
	probeOK  bool
	probeErr error
}

func (f *fakeRepo) Create(_ context.Context, deployID string, appID int64, strategy string) (repositories.Rollout, error) {
	f.createDeployID, f.createAppID, f.createStrategy = deployID, appID, strategy
	if f.createErr != nil {
		return repositories.Rollout{}, f.createErr
	}
	return repositories.Rollout{DeployID: deployID, AppID: appID, Strategy: strategy, Phase: "starting"}, nil
}

func (f *fakeRepo) Get(_ context.Context, deployID string) (repositories.Rollout, error) {
	f.gotDeployID = deployID
	return repositories.Rollout{DeployID: deployID}, f.getErr
}

func (f *fakeRepo) Active(_ context.Context, appID int64) (repositories.Rollout, error) {
	f.activeAppID = appID
	return f.active, f.activeErr
}

func (f *fakeRepo) SetStep(_ context.Context, deployID string, step, weight int) error {
	f.setStepID, f.setStepStep, f.setStepWeight = deployID, step, weight
	return f.setStepErr
}

func (f *fakeRepo) SetPhase(_ context.Context, deployID, phase, note string) error {
	f.setPhaseID, f.setPhasePhase, f.setPhaseNote = deployID, phase, note
	return f.setPhaseErr
}

func (f *fakeRepo) RequestPhase(_ context.Context, deployID, phase string) (bool, error) {
	f.requestID, f.requestPhase = deployID, phase
	return f.requestOK, f.requestErr
}

func (f *fakeRepo) AddProbe(_ context.Context, deployID string, ok bool) error {
	f.probeID, f.probeOK = deployID, ok
	return f.probeErr
}

func TestRolloutActive(t *testing.T) {
	for _, phase := range []string{"starting", "stepping", "promoting", "promote-requested", "abort-requested"} {
		if !RolloutActive(phase) {
			t.Errorf("RolloutActive(%q) = false, want true", phase)
		}
	}
	for _, phase := range []string{"done", "aborted"} {
		if RolloutActive(phase) {
			t.Errorf("RolloutActive(%q) = true, want false", phase)
		}
	}
}

func TestServiceDelegates(t *testing.T) {
	repo := &fakeRepo{active: repositories.Rollout{DeployID: "d1"}, requestOK: true}
	svc := NewService(repo)
	ctx := context.Background()

	ro, err := svc.Create(ctx, "d1", 7, "canary")
	if err != nil || ro.Phase != "starting" || repo.createDeployID != "d1" || repo.createAppID != 7 || repo.createStrategy != "canary" {
		t.Fatalf("create = %+v, %v; repo = %+v", ro, err, repo)
	}
	if _, err := svc.Get(ctx, "d1"); err != nil || repo.gotDeployID != "d1" {
		t.Fatalf("get = %v; repo id = %q", err, repo.gotDeployID)
	}
	active, err := svc.Active(ctx, 7)
	if err != nil || active.DeployID != "d1" || repo.activeAppID != 7 {
		t.Fatalf("active = %+v, %v; appID = %d", active, err, repo.activeAppID)
	}
	if err := svc.SetStep(ctx, "d1", 2, 50); err != nil || repo.setStepID != "d1" || repo.setStepStep != 2 || repo.setStepWeight != 50 {
		t.Fatalf("set step = %v; repo = %+v", err, repo)
	}
	if err := svc.SetPhase(ctx, "d1", "done", "reason"); err != nil || repo.setPhaseID != "d1" || repo.setPhasePhase != "done" || repo.setPhaseNote != "reason" {
		t.Fatalf("set phase = %v; repo = %+v", err, repo)
	}
	ok, err := svc.RequestPhase(ctx, "d1", "promote-requested")
	if err != nil || !ok || repo.requestID != "d1" || repo.requestPhase != "promote-requested" {
		t.Fatalf("request = %v, %v; repo = %+v", ok, err, repo)
	}
	if err := svc.AddProbe(ctx, "d1", true); err != nil || repo.probeID != "d1" || !repo.probeOK {
		t.Fatalf("add probe = %v; repo = %+v", err, repo)
	}
}

func TestServicePropagatesErrors(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeRepo{
		createErr:   boom,
		getErr:      boom,
		activeErr:   boom,
		setStepErr:  boom,
		setPhaseErr: boom,
		requestErr:  boom,
		probeErr:    boom,
	}
	svc := NewService(repo)
	ctx := context.Background()

	if _, err := svc.Create(ctx, "d1", 1, "canary"); !errors.Is(err, boom) {
		t.Fatalf("create err = %v, want boom", err)
	}
	if _, err := svc.Get(ctx, "d1"); !errors.Is(err, boom) {
		t.Fatalf("get err = %v, want boom", err)
	}
	if _, err := svc.Active(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("active err = %v, want boom", err)
	}
	if err := svc.SetStep(ctx, "d1", 1, 10); !errors.Is(err, boom) {
		t.Fatalf("set step err = %v, want boom", err)
	}
	if err := svc.SetPhase(ctx, "d1", "done", ""); !errors.Is(err, boom) {
		t.Fatalf("set phase err = %v, want boom", err)
	}
	if ok, err := svc.RequestPhase(ctx, "d1", "abort-requested"); ok || !errors.Is(err, boom) {
		t.Fatalf("request = %v, %v, want false, boom", ok, err)
	}
	if err := svc.AddProbe(ctx, "d1", false); !errors.Is(err, boom) {
		t.Fatalf("probe err = %v, want boom", err)
	}
}

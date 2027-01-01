package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/policy/repositories"
)

type fakePolicyRepo struct {
	policy     repositories.AppPolicy
	getErr     error
	saved      *repositories.AppPolicy
	copyFrom   int64
	copyTo     int64
	outcome    repositories.DeployOutcome
	outcomeID  string
	progressID string
	progress   [2]int
	failID     string
	failReason string
	readyID    string
	readyAt    time.Time
}

func (f *fakePolicyRepo) GetAppPolicy(context.Context, int64) (repositories.AppPolicy, error) {
	return f.policy, f.getErr
}
func (f *fakePolicyRepo) SaveAppPolicy(_ context.Context, p repositories.AppPolicy) error {
	f.saved = &p
	return nil
}
func (f *fakePolicyRepo) CopyAppPolicy(_ context.Context, from, to int64) error {
	f.copyFrom, f.copyTo = from, to
	return nil
}
func (f *fakePolicyRepo) GetDeployOutcome(_ context.Context, deployID string) (repositories.DeployOutcome, error) {
	f.outcomeID = deployID
	return f.outcome, nil
}
func (f *fakePolicyRepo) SetDeployProgress(_ context.Context, deployID string, ready, want int) error {
	f.progressID, f.progress = deployID, [2]int{ready, want}
	return nil
}
func (f *fakePolicyRepo) SetDeployFailReason(_ context.Context, deployID, reason string) error {
	f.failID, f.failReason = deployID, reason
	return nil
}
func (f *fakePolicyRepo) SetDeployReady(_ context.Context, deployID string, at time.Time) error {
	f.readyID, f.readyAt = deployID, at
	return nil
}

func TestGetAppPolicyDefaultsOnMissingRow(t *testing.T) {
	repo := &fakePolicyRepo{getErr: repositories.ErrNotFound}
	svc := NewService(repo)
	got, err := svc.GetAppPolicy(context.Background(), 7)
	if err != nil || got.AppID != 7 || got.Strategy != "rolling" || !got.AutoRollback || len(got.CanarySteps) != 2 {
		t.Fatalf("default = %+v, %v", got, err)
	}

	repo.getErr = errors.New("boom")
	if _, err := svc.GetAppPolicy(context.Background(), 7); err == nil || err.Error() != "boom" {
		t.Fatalf("error = %v", err)
	}
}

func TestSetAppPolicyValidatesBeforePersisting(t *testing.T) {
	repo := &fakePolicyRepo{}
	svc := NewService(repo)
	bad := repositories.DefaultAppPolicy(3)
	bad.RolloutTimeout = 1
	if err := svc.SetAppPolicy(context.Background(), bad); err == nil {
		t.Fatal("invalid policy saved")
	}
	if repo.saved != nil {
		t.Fatalf("saved invalid policy: %+v", repo.saved)
	}

	good := repositories.DefaultAppPolicy(3)
	good.Strategy = "canary"
	if err := svc.SetAppPolicy(context.Background(), good); err != nil {
		t.Fatal(err)
	}
	if repo.saved == nil || repo.saved.AppID != 3 || repo.saved.Strategy != "canary" {
		t.Fatalf("saved = %+v", repo.saved)
	}
}

func TestCopyAndDeployOutcomeDelegation(t *testing.T) {
	repo := &fakePolicyRepo{outcome: repositories.DeployOutcome{Ready: 1, Want: 3, FailReason: "x"}}
	svc := NewService(repo)
	ctx := context.Background()
	if err := svc.CopyAppPolicy(ctx, 1, 2); err != nil || repo.copyFrom != 1 || repo.copyTo != 2 {
		t.Fatalf("copy = %d->%d err=%v", repo.copyFrom, repo.copyTo, err)
	}
	o, err := svc.GetDeployOutcome(ctx, "d1")
	if err != nil || o.FailReason != "x" || o.Ready != 1 || o.Want != 3 || repo.outcomeID != "d1" {
		t.Fatalf("outcome = %+v %v", o, err)
	}
	if err := svc.SetDeployProgress(ctx, "d2", 2, 4); err != nil || repo.progressID != "d2" || repo.progress != [2]int{2, 4} {
		t.Fatalf("progress = %s %v %v", repo.progressID, repo.progress, err)
	}
	if err := svc.SetDeployFailReason(ctx, "d3", "crash"); err != nil || repo.failID != "d3" || repo.failReason != "crash" {
		t.Fatalf("fail = %s %q %v", repo.failID, repo.failReason, err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := svc.SetDeployReady(ctx, "d4", at); err != nil || repo.readyID != "d4" || !repo.readyAt.Equal(at) {
		t.Fatalf("ready = %s %v %v", repo.readyID, repo.readyAt, err)
	}
}

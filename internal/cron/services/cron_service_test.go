package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/cron/repositories"
)

type fakeCronRepo struct {
	live      bool
	triggered string
	err       error
}

func (f *fakeCronRepo) SetSuspended(context.Context, int64, bool) error { return f.err }
func (f *fakeCronRepo) LatestDeploymentLive(context.Context, int64) (bool, error) {
	return f.live, f.err
}
func (f *fakeCronRepo) TriggerCronJob(_ context.Context, _ string, _ string, _ int64) (string, error) {
	return f.triggered, f.err
}
func (f *fakeCronRepo) CronRuns(context.Context, string, string) ([]repositories.Run, error) {
	return []repositories.Run{{Name: "r1"}}, f.err
}

func TestCronServiceSuspendTriggerAndRuns(t *testing.T) {
	repo := &fakeCronRepo{live: true}
	synced := false
	svc := NewControlService(repo, func(context.Context, repositories.App, bool) error {
		synced = true
		return nil
	})
	if err := svc.SetSuspended(context.Background(), repositories.App{ID: 1}, true); err != nil || !synced {
		t.Fatalf("suspend err=%v synced=%v", err, synced)
	}
	if job, err := svc.Trigger(context.Background(), repositories.App{ID: 1, Name: "nightly", Namespace: "ns"}); err != nil || job != "" {
		t.Fatalf("trigger job=%q err=%v", job, err)
	}
	repo.live = false
	if _, err := svc.Trigger(context.Background(), repositories.App{ID: 1}); !errors.Is(err, ErrNotDeployed) {
		t.Fatalf("not deployed err=%v", err)
	}
	if runs, err := svc.Runs(context.Background(), repositories.App{Name: "nightly", Namespace: "ns"}); err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
}

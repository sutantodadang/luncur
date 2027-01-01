package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/jobrun/repositories"
)

type fakeRepo struct {
	createAppID     int64
	createNodes     int
	createFramework string
	createErr       error

	gotID  int64
	getErr error

	finishID       int64
	finishStatus   string
	finishExitCode *int64
	finishErr      error

	listAppID int64
	list      []repositories.JobRun
	listErr   error

	running    []repositories.JobRun
	runningErr error
}

func (f *fakeRepo) Create(_ context.Context, appID int64, nodes int, framework string) (repositories.JobRun, error) {
	f.createAppID, f.createNodes, f.createFramework = appID, nodes, framework
	if f.createErr != nil {
		return repositories.JobRun{}, f.createErr
	}
	return repositories.JobRun{ID: 1, AppID: appID, Status: "running", Nodes: nodes, Framework: framework}, nil
}

func (f *fakeRepo) Get(_ context.Context, id int64) (repositories.JobRun, error) {
	f.gotID = id
	return repositories.JobRun{ID: id}, f.getErr
}

func (f *fakeRepo) Finish(_ context.Context, id int64, status string, exitCode *int64) error {
	f.finishID, f.finishStatus, f.finishExitCode = id, status, exitCode
	return f.finishErr
}

func (f *fakeRepo) List(_ context.Context, appID int64) ([]repositories.JobRun, error) {
	f.listAppID = appID
	return f.list, f.listErr
}

func (f *fakeRepo) Running(context.Context) ([]repositories.JobRun, error) {
	return f.running, f.runningErr
}

func TestCreateDefaultsNodesAndDelegates(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewService(repo)

	run, err := svc.Create(context.Background(), 5, 0, "torch")
	if err != nil {
		t.Fatal(err)
	}
	if repo.createAppID != 5 || repo.createNodes != 1 || repo.createFramework != "torch" {
		t.Fatalf("create delegation = %+v", repo)
	}
	if run.AppID != 5 || run.Nodes != 1 || run.Framework != "torch" || run.Status != "running" {
		t.Fatalf("created run = %+v", run)
	}

	if _, err := svc.Create(context.Background(), 5, 4, ""); err != nil {
		t.Fatal(err)
	}
	if repo.createNodes != 4 {
		t.Fatalf("explicit nodes = %d, want 4", repo.createNodes)
	}
}

func TestFinishValidation(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewService(repo)

	err := svc.Finish(context.Background(), 1, "running", nil)
	if err == nil || err.Error() != "finish status must be succeeded or failed" {
		t.Fatalf("err = %v, want validation error", err)
	}
	if repo.finishID != 0 {
		t.Fatal("repo Finish called on invalid status")
	}

	code := int64(3)
	if err := svc.Finish(context.Background(), 7, "failed", &code); err != nil {
		t.Fatal(err)
	}
	if repo.finishID != 7 || repo.finishStatus != "failed" || repo.finishExitCode != &code {
		t.Fatalf("finish delegation = %+v", repo)
	}
	if err := svc.Finish(context.Background(), 8, "succeeded", nil); err != nil {
		t.Fatal(err)
	}
}

func TestGetListRunningAndErrors(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeRepo{
		getErr:  repositories.ErrNotFound,
		list:    []repositories.JobRun{{ID: 2}, {ID: 1}},
		running: []repositories.JobRun{{ID: 3}},
	}
	svc := NewService(repo)

	if _, err := svc.Get(context.Background(), 42); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("get err = %v, want ErrNotFound", err)
	}
	if repo.gotID != 42 {
		t.Fatalf("got id = %d, want 42", repo.gotID)
	}
	list, err := svc.List(context.Background(), 9)
	if err != nil || len(list) != 2 || repo.listAppID != 9 {
		t.Fatalf("list = %+v, %v; appID=%d", list, err, repo.listAppID)
	}
	running, err := svc.Running(context.Background())
	if err != nil || len(running) != 1 || running[0].ID != 3 {
		t.Fatalf("running = %+v, %v", running, err)
	}

	repoErr := &fakeRepo{listErr: boom, runningErr: boom}
	svc = NewService(repoErr)
	if _, err := svc.List(context.Background(), 1); !errors.Is(err, boom) {
		t.Fatalf("list err = %v, want boom", err)
	}
	if _, err := svc.Running(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("running err = %v, want boom", err)
	}
}

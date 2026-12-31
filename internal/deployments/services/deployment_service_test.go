package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/deployments/repositories"
)

type fakeDeploymentRepo struct {
	createErr     error
	createCalls   int
	rolledBack    bool
	lastParams    repositories.CreateParams
	stored        map[string]repositories.Deployment
	notFound      bool
	unfinishedErr error
	err           error
}

func newFakeDeploymentRepo() *fakeDeploymentRepo {
	return &fakeDeploymentRepo{stored: map[string]repositories.Deployment{}}
}

func (f *fakeDeploymentRepo) Insert(_ context.Context, p repositories.CreateParams) error {
	f.createCalls++
	f.lastParams = p
	if f.createErr != nil {
		return f.createErr
	}
	f.stored[p.ID] = repositories.Deployment{ID: p.ID, AppID: p.AppID, Status: p.Status, ImageRef: p.ImageRef}
	return nil
}

func (f *fakeDeploymentRepo) InsertRollback(_ context.Context, p repositories.CreateParams) error {
	f.rolledBack = true
	return f.Insert(context.Background(), p)
}

func (f *fakeDeploymentRepo) Get(_ context.Context, id string) (repositories.Deployment, error) {
	if f.notFound {
		return repositories.Deployment{}, repositories.ErrNotFound
	}
	d, ok := f.stored[id]
	if !ok {
		return repositories.Deployment{}, repositories.ErrNotFound
	}
	return d, nil
}

func (f *fakeDeploymentRepo) Latest(context.Context, int64) (repositories.Deployment, error) {
	return repositories.Deployment{}, f.err
}

func (f *fakeDeploymentRepo) LatestLive(context.Context, int64) (repositories.Deployment, error) {
	return repositories.Deployment{}, f.err
}

func (f *fakeDeploymentRepo) SetStatus(context.Context, string, string) error { return f.err }
func (f *fakeDeploymentRepo) SetImage(context.Context, string, string) error  { return f.err }
func (f *fakeDeploymentRepo) SetLog(context.Context, string, string) error    { return f.err }

func (f *fakeDeploymentRepo) CountByApp(context.Context, int64) (int64, error) { return 0, f.err }

func (f *fakeDeploymentRepo) LatestStatusesForProject(context.Context, int64) (map[int64]string, error) {
	return nil, f.err
}

func (f *fakeDeploymentRepo) Stuck(context.Context, int) ([]repositories.Deployment, error) {
	return nil, f.err
}

func (f *fakeDeploymentRepo) Unfinished(context.Context) ([]repositories.Deployment, error) {
	return nil, f.err
}

func (f *fakeDeploymentRepo) ListByApp(context.Context, int64) ([]repositories.Deployment, error) {
	return nil, f.err
}

func TestCreateDeploymentRetriesUniqueCollision(t *testing.T) {
	repo := &sequencedRepo{
		fakeDeploymentRepo: newFakeDeploymentRepo(),
		failIDs:            map[string]bool{"dup": true},
	}
	ids := []string{"dup", "fresh"}
	calls := 0
	svc := NewService(repo, func() string {
		id := ids[calls]
		calls++
		return id
	})
	got, err := svc.CreateDeployment(context.Background(), 5, "building", "img:1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "fresh" || repo.calls != 2 || repo.lastParams.Status != "building" || repo.lastParams.ImageRef != "img:1" {
		t.Fatalf("created = %+v calls=%d params=%+v", got, repo.calls, repo.lastParams)
	}

	attempts := 0
	svc = NewService(&alwaysUniqueRepo{}, func() string {
		attempts++
		return "x"
	})
	_, err = svc.CreateDeployment(context.Background(), 5, "building", "img:1", 0)
	if err == nil || err.Error() != "insert deployment: UNIQUE constraint failed: deployments.id" {
		t.Fatalf("exhausted error = %v", err)
	}
	if attempts != maxIDInsertAttempts {
		t.Fatalf("id attempts = %d, want %d", attempts, maxIDInsertAttempts)
	}

	nonUnique := &sequencedRepo{fakeDeploymentRepo: newFakeDeploymentRepo(), failErr: errors.New("FK failed")}
	svc = NewService(nonUnique, func() string { return "id" })
	_, err = svc.CreateDeployment(context.Background(), 5, "building", "img:1", 0)
	if err == nil || err.Error() != "insert deployment: FK failed" || nonUnique.calls != 1 {
		t.Fatalf("non-unique error = %v calls=%d", err, nonUnique.calls)
	}
}

type sequencedRepo struct {
	*fakeDeploymentRepo
	failIDs map[string]bool
	failErr error
	calls   int
}

func (r *sequencedRepo) Insert(ctx context.Context, p repositories.CreateParams) error {
	r.calls++
	if r.failErr != nil {
		return r.failErr
	}
	if r.failIDs[p.ID] {
		return errors.New("UNIQUE constraint failed: deployments.id")
	}
	return r.fakeDeploymentRepo.Insert(ctx, p)
}

type alwaysUniqueRepo struct{ fakeDeploymentRepo }

func (r *alwaysUniqueRepo) Insert(context.Context, repositories.CreateParams) error {
	return errors.New("UNIQUE constraint failed: deployments.id")
}

func TestCreateRollbackDeploymentWrapsAndUsesRollbackInsert(t *testing.T) {
	repo := newFakeDeploymentRepo()
	svc := NewService(repo, func() string { return "rb1" })
	got, err := svc.CreateRollbackDeployment(context.Background(), 3, "img:9", 4, "dep1")
	if err != nil {
		t.Fatal(err)
	}
	if !repo.rolledBack || got.ID != "rb1" || repo.lastParams.RolledBackFrom != "dep1" || repo.lastParams.CreatedBy != 4 {
		t.Fatalf("rollback = %+v params=%+v", got, repo.lastParams)
	}

	repo2 := newFakeDeploymentRepo()
	repo2.createErr = errors.New("FK failed")
	svc2 := NewService(repo2, func() string { return "rb2" })
	_, err = svc2.CreateRollbackDeployment(context.Background(), 3, "img:9", 0, "dep1")
	if err == nil || err.Error() != "insert rollback deployment: FK failed" || repo2.createCalls != 1 {
		t.Fatalf("error = %v calls=%d", err, repo2.createCalls)
	}
}

func TestDeploymentServiceDelegates(t *testing.T) {
	repo := newFakeDeploymentRepo()
	repo.notFound = true
	svc := NewService(repo, func() string { return "id" })
	ctx := context.Background()

	if _, err := svc.Get(ctx, "missing"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("get = %v, want ErrNotFound", err)
	}
	boom := errors.New("boom")
	repo.err = boom
	if err := svc.SetStatus(ctx, "id", "live"); !errors.Is(err, boom) {
		t.Fatalf("set status = %v", err)
	}
	if err := svc.SetImage(ctx, "id", "img"); !errors.Is(err, boom) {
		t.Fatalf("set image = %v", err)
	}
	if err := svc.SetLog(ctx, "id", "log"); !errors.Is(err, boom) {
		t.Fatalf("set log = %v", err)
	}
	if _, err := svc.Latest(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("latest = %v", err)
	}
	if _, err := svc.LatestLive(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("latest live = %v", err)
	}
	if _, err := svc.Count(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("count = %v", err)
	}
	if _, err := svc.LatestStatusesForProject(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("statuses = %v", err)
	}
	if _, err := svc.Stuck(ctx, 30); !errors.Is(err, boom) {
		t.Fatalf("stuck = %v", err)
	}
	if _, err := svc.Unfinished(ctx); !errors.Is(err, boom) {
		t.Fatalf("unfinished = %v", err)
	}
	if _, err := svc.List(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("list = %v", err)
	}
}

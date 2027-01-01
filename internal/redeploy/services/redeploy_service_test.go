package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/redeploy/repositories"
)

type fakeRedeployRepo struct {
	latest    repositories.Deployment
	latestErr error
	latestN   int

	created     repositories.Deployment
	createErr   error
	createN     int
	createAppID int64
	createState string
	createImage string
	createBy    int64
}

func (f *fakeRedeployRepo) LatestDeployment(context.Context, int64) (repositories.Deployment, error) {
	f.latestN++
	if f.latestErr != nil {
		return repositories.Deployment{}, f.latestErr
	}
	return f.latest, nil
}

func (f *fakeRedeployRepo) CreateDeployment(_ context.Context, appID int64, status, imageRef string, createdBy int64) (repositories.Deployment, error) {
	f.createN++
	f.createAppID = appID
	f.createState = status
	f.createImage = imageRef
	f.createBy = createdBy
	if f.createErr != nil {
		return repositories.Deployment{}, f.createErr
	}
	return f.created, nil
}

func (f *fakeRedeployRepo) GetEnvironmentByID(context.Context, int64) (repositories.Environment, error) {
	return repositories.Environment{}, nil
}

func TestRedeployImageAppCreatesAndApplies(t *testing.T) {
	repo := &fakeRedeployRepo{
		latest:  repositories.Deployment{ID: "d1", AppID: 10, Seq: 1, ImageRef: "nginx:1"},
		created: repositories.Deployment{ID: "d2", AppID: 10, Seq: 2, Status: "deploying", ImageRef: "nginx:1"},
	}
	applied := false
	svc := NewService(Dependencies{
		Repository: repo,
		ApplyImage: func(_ context.Context, _ repositories.Project, _ repositories.Environment, _ repositories.App, d repositories.Deployment, image string) error {
			applied = true
			if d.ID != "d2" || image != "nginx:1" {
				t.Fatalf("applied deployment=%+v image=%q", d, image)
			}
			return nil
		},
	})
	p := repositories.Project{ID: 1, Name: "web", DefaultEnv: "production"}
	env := repositories.Environment{ID: 2, Name: "production"}
	a := repositories.App{ID: 10, Name: "api", EnvironmentID: 2}
	d, err := svc.Redeploy(context.Background(), p, env, a, 77)
	if err != nil {
		t.Fatal(err)
	}
	if !applied {
		t.Fatal("ApplyImage not called")
	}
	if d.ID != "d2" || d.Status != "deploying" {
		t.Fatalf("returned deployment=%+v", d)
	}
	if repo.latestN != 1 || repo.createN != 1 {
		t.Fatalf("repo calls latest=%d create=%d", repo.latestN, repo.createN)
	}
	if repo.createAppID != 10 || repo.createState != "deploying" || repo.createImage != "nginx:1" || repo.createBy != 77 {
		t.Fatalf("create args app=%d status=%q image=%q by=%d", repo.createAppID, repo.createState, repo.createImage, repo.createBy)
	}
}

func TestRedeployGitAppUsesBuildHook(t *testing.T) {
	repo := &fakeRedeployRepo{}
	called := false
	svc := NewService(Dependencies{
		Repository: repo,
		DeployGit: func(p repositories.Project, env repositories.Environment, a repositories.App, userID int64) (repositories.Deployment, error) {
			called = true
			if p.ID != 1 || env.ID != 2 || a.ID != 10 || userID != 77 {
				t.Fatalf("git hook args p=%+v env=%+v app=%+v user=%d", p, env, a, userID)
			}
			return repositories.Deployment{ID: "d3", AppID: 10, Seq: 3, Status: "building"}, nil
		},
	})
	d, err := svc.Redeploy(context.Background(),
		repositories.Project{ID: 1}, repositories.Environment{ID: 2},
		repositories.App{ID: 10, SourceType: "git"}, 77)
	if err != nil {
		t.Fatal(err)
	}
	if !called || d.ID != "d3" || d.Status != "building" {
		t.Fatalf("called=%v d=%+v", called, d)
	}
	if repo.latestN != 0 || repo.createN != 0 {
		t.Fatalf("image repo path called for git app: latest=%d create=%d", repo.latestN, repo.createN)
	}
}

func TestRedeployEjectedAppBlocked(t *testing.T) {
	repo := &fakeRedeployRepo{}
	gitCalled := false
	svc := NewService(Dependencies{
		Repository: repo,
		DeployGit: func(repositories.Project, repositories.Environment, repositories.App, int64) (repositories.Deployment, error) {
			gitCalled = true
			return repositories.Deployment{}, nil
		},
	})
	if _, err := svc.Redeploy(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 1, Ejected: true}, 1); !errors.Is(err, ErrAppEjected) {
		t.Fatalf("ejected err=%v", err)
	}
	if gitCalled || repo.latestN != 0 || repo.createN != 0 {
		t.Fatalf("adapters called for ejected app: git=%v latest=%d create=%d", gitCalled, repo.latestN, repo.createN)
	}
}

func TestRedeployNoDeploySentinel(t *testing.T) {
	for _, tc := range []struct {
		name string
		repo *fakeRedeployRepo
	}{
		{"never deployed", &fakeRedeployRepo{latestErr: repositories.ErrNotFound}},
		{"latest without image", &fakeRedeployRepo{latest: repositories.Deployment{ID: "d1", ImageRef: ""}}},
	} {
		svc := NewService(Dependencies{Repository: tc.repo})
		if _, err := svc.Redeploy(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10}, 1); !errors.Is(err, ErrNoDeployYet) {
			t.Fatalf("%s: err=%v", tc.name, err)
		}
		if tc.repo.createN != 0 {
			t.Fatalf("%s: created deployment %d times", tc.name, tc.repo.createN)
		}
	}
}

func TestRedeployPropagatesRepositoryAndHookErrors(t *testing.T) {
	latestErr := errors.New("db down")
	svc := NewService(Dependencies{Repository: &fakeRedeployRepo{latestErr: latestErr}})
	if _, err := svc.Redeploy(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10}, 1); !errors.Is(err, latestErr) {
		t.Fatalf("latest err=%v", err)
	}

	createErr := errors.New("insert failed")
	repo := &fakeRedeployRepo{
		latest:    repositories.Deployment{ID: "d1", ImageRef: "nginx:1"},
		createErr: createErr,
	}
	svc = NewService(Dependencies{Repository: repo})
	if _, err := svc.Redeploy(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10}, 1); !errors.Is(err, createErr) {
		t.Fatalf("create err=%v", err)
	}

	applyErr := ErrBuildUnavailable
	repo = &fakeRedeployRepo{
		latest:  repositories.Deployment{ID: "d1", ImageRef: "nginx:1"},
		created: repositories.Deployment{ID: "d2", Status: "deploying", ImageRef: "nginx:1"},
	}
	svc = NewService(Dependencies{
		Repository: repo,
		ApplyImage: func(context.Context, repositories.Project, repositories.Environment, repositories.App, repositories.Deployment, string) error {
			return applyErr
		},
	})
	if _, err := svc.Redeploy(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10}, 1); !errors.Is(err, applyErr) {
		t.Fatalf("apply err=%v", err)
	}

	gitErr := ErrKubeUnavailable
	svc = NewService(Dependencies{
		Repository: &fakeRedeployRepo{},
		DeployGit: func(repositories.Project, repositories.Environment, repositories.App, int64) (repositories.Deployment, error) {
			return repositories.Deployment{}, gitErr
		},
	})
	if _, err := svc.Redeploy(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10, SourceType: "git"}, 1); !errors.Is(err, gitErr) {
		t.Fatalf("git err=%v", err)
	}
}

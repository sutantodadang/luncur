package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/preview/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakePreviewRepo struct {
	repositories.Repository
	envs       []store.Environment
	apps       []store.App
	env        store.Environment
	envErr     error
	projects   []store.Project
	deletedEnv int
}

func (f *fakePreviewRepo) ListProjects(context.Context) ([]store.Project, error) {
	return f.projects, nil
}
func (f *fakePreviewRepo) ListEnvironments(context.Context, int64) ([]store.Environment, error) {
	return f.envs, nil
}
func (f *fakePreviewRepo) ListAppsInEnv(context.Context, int64) ([]store.App, error) {
	return f.apps, nil
}
func (f *fakePreviewRepo) GetEnvironment(context.Context, int64, string) (store.Environment, error) {
	if f.envErr != nil {
		return store.Environment{}, f.envErr
	}
	return f.env, nil
}
func (f *fakePreviewRepo) DeleteEnvironment(_ context.Context, _ int64) error {
	f.deletedEnv++
	return nil
}
func (f *fakePreviewRepo) AddonsForEnv(context.Context, int64) ([]store.Addon, error) {
	return nil, nil
}
func (f *fakePreviewRepo) TouchEnvironment(context.Context, int64) error { return nil }
func (f *fakePreviewRepo) GetSetting(context.Context, string) (string, error) {
	return "", errors.New("unset")
}

func TestSanitizeAndPreviewJSON(t *testing.T) {
	if got := SanitizeBranch("Feature/Big Thing"); got != "feature-big-thing" {
		t.Fatalf("sanitize = %q", got)
	}
	if got := SanitizeBranch(""); got != "branch" {
		t.Fatalf("empty sanitize = %q", got)
	}
	repo := &fakePreviewRepo{
		envs: []store.Environment{{Name: "pr1", Namespace: "ns", Kind: "preview", SourceBranch: "feature/x"}, {Name: "prod", Kind: "standing"}},
		apps: []store.App{{Name: "api", Internal: false}, {Name: "db", Internal: true}},
	}
	svc := NewService(Dependencies{
		Repository: repo,
		AppURL: func(store.Project, store.Environment, store.App) string {
			return "http://public"
		},
	})
	out, err := svc.ListPreviews(context.Background(), store.Project{ID: 1})
	if err != nil || len(out) != 1 {
		t.Fatalf("list out=%v err=%v", out, err)
	}
	apps := out[0]["apps"].([]map[string]any)
	if apps[0]["url"] != "http://public" || apps[1]["url"] != "http://db.ns.svc.cluster.local" {
		t.Fatalf("apps = %v", apps)
	}
}

func TestTeardownAndReap(t *testing.T) {
	repo := &fakePreviewRepo{
		projects: []store.Project{{ID: 1, Name: "p"}},
		envs:     []store.Environment{{ID: 2, Kind: "preview", Name: "old", LastActiveAt: "2020-01-01 00:00:00"}},
	}
	svc := NewService(Dependencies{
		Repository:    repo,
		KubeAvailable: func() bool { return false },
		Now:           func() time.Time { return time.Unix(1700000000, 0) },
	})
	svc.ReapPreviews(context.Background())
	if repo.deletedEnv != 1 {
		t.Fatalf("reaped envs = %d", repo.deletedEnv)
	}
	if err := svc.TeardownPreview(context.Background(), store.Project{Name: "p"}, store.Environment{Name: "prod", Kind: "standing"}); err == nil {
		t.Fatal("standing teardown accepted")
	}
	repo.env = store.Environment{Name: "prod", Kind: "standing"}
	if err := svc.DeletePreview(context.Background(), store.Project{ID: 1}, "prod"); !errors.Is(err, ErrNoPreview) {
		t.Fatalf("delete standing err=%v", err)
	}
	repo.envErr = store.ErrNotFound
	if err := svc.DeletePreview(context.Background(), store.Project{ID: 1}, "nope"); !errors.Is(err, ErrNoPreview) {
		t.Fatalf("delete missing err=%v", err)
	}
}

package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/envcopy/repositories"
)

type fakeEnvCopyRepo struct {
	envs       map[string]repositories.Environment
	sourceApps []repositories.App
	targetApps map[string]repositories.App
	vars       map[int64]map[string][]byte
	created    int
	updated    int
	cloned     int
}

func (f *fakeEnvCopyRepo) GetEnvironment(_ context.Context, _ int64, name string) (repositories.Environment, error) {
	if e, ok := f.envs[name]; ok {
		return e, nil
	}
	return repositories.Environment{}, repositories.ErrNotFound
}
func (f *fakeEnvCopyRepo) ListAppsInEnv(context.Context, int64) ([]repositories.App, error) {
	return f.sourceApps, nil
}
func (f *fakeEnvCopyRepo) GetAppInEnv(_ context.Context, _ int64, name string) (repositories.App, error) {
	if a, ok := f.targetApps[name]; ok {
		return a, nil
	}
	return repositories.App{}, repositories.ErrNotFound
}
func (f *fakeEnvCopyRepo) CreateAppInEnv(_ context.Context, _ int64, name string, port int, kind, schedule string) (repositories.App, error) {
	if f.targetApps == nil {
		f.targetApps = map[string]repositories.App{}
	}
	a := repositories.App{ID: int64(len(f.targetApps) + 10), Name: name, Port: port, Kind: kind, Schedule: schedule}
	f.targetApps[name] = a
	return a, nil
}
func (f *fakeEnvCopyRepo) SetReplicas(context.Context, int64, int) error                { return nil }
func (f *fakeEnvCopyRepo) SetResources(context.Context, int64, int64, int64) error      { return nil }
func (f *fakeEnvCopyRepo) SetHealthPath(context.Context, int64, string) error           { return nil }
func (f *fakeEnvCopyRepo) SetInternal(context.Context, int64, bool) error               { return nil }
func (f *fakeEnvCopyRepo) SetGPU(context.Context, int64, int64) error                   { return nil }
func (f *fakeEnvCopyRepo) SetInjectS3(context.Context, int64, bool) error               { return nil }
func (f *fakeEnvCopyRepo) SetAppGitSource(context.Context, int64, string, string) error { return nil }
func (f *fakeEnvCopyRepo) ListEnv(_ context.Context, appID int64) (map[string][]byte, error) {
	return f.vars[appID], nil
}
func (f *fakeEnvCopyRepo) ReplaceEnv(_ context.Context, appID int64, vars map[string][]byte) error {
	if f.vars == nil {
		f.vars = map[int64]map[string][]byte{}
	}
	f.vars[appID] = vars
	return nil
}
func (f *fakeEnvCopyRepo) CopyAppPolicy(context.Context, int64, int64) error { return nil }

func TestCopyEnvsAppsAddonsAndErrors(t *testing.T) {
	repo := &fakeEnvCopyRepo{
		envs: map[string]repositories.Environment{"prod": {ID: 1, Name: "prod"}, "stg": {ID: 2, Name: "stg"}},
		sourceApps: []repositories.App{
			{ID: 1, Name: "api", Port: 8080, Kind: "web", Replicas: 3, HealthPath: "/h"},
			{ID: 2, Name: "worker", Port: 0, Kind: "web", Schedule: "x"},
		},
		targetApps: map[string]repositories.App{"worker": {ID: 9, Name: "worker", Port: 0, Kind: "worker"}},
		vars:       map[int64]map[string][]byte{1: {"K": []byte("V")}},
	}
	cloned := false
	svc := NewService(Dependencies{
		Repository: repo,
		CloneAddons: func(context.Context, repositories.Environment, repositories.Environment) (int, []string) {
			cloned = true
			return 2, []string{"warn"}
		},
	})
	sum, err := svc.CopyByName(context.Background(), 1, "prod", "stg")
	if err != nil {
		t.Fatal(err)
	}
	if !cloned || sum.AppsCreated != 1 || sum.AppsUpdated != 1 || sum.AddonsCloned != 2 || len(sum.Warnings) != 2 {
		t.Fatalf("sum = %+v cloned=%v", sum, cloned)
	}
	if string(repo.vars[repo.targetApps["api"].ID]["K"]) != "V" {
		t.Fatal("vars not copied")
	}
	if _, err := svc.CopyByName(context.Background(), 1, "missing", "stg"); !errors.Is(err, ErrSourceEnvNotFound) {
		t.Fatalf("source err=%v", err)
	}
	if _, err := svc.CopyByName(context.Background(), 1, "prod", "missing"); !errors.Is(err, ErrTargetEnvNotFound) {
		t.Fatalf("target err=%v", err)
	}
}

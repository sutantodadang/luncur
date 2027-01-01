package services

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/sutantodadang/luncur/internal/podgc/repositories"
)

type fakePodgcRepo struct {
	projects    []repositories.Project
	projectsErr error
	envs        map[int64][]repositories.Environment
	envErr      map[int64]error

	failedN   map[string]int
	failedErr map[string]error
	orphanN   map[string]int
	orphanErr map[string]error

	failedCalls []string
	orphanCalls []string
}

func (f *fakePodgcRepo) ListProjects(context.Context) ([]repositories.Project, error) {
	if f.projectsErr != nil {
		return nil, f.projectsErr
	}
	return f.projects, nil
}

func (f *fakePodgcRepo) ListEnvironments(_ context.Context, projectID int64) ([]repositories.Environment, error) {
	if err := f.envErr[projectID]; err != nil {
		return nil, err
	}
	return f.envs[projectID], nil
}

func (f *fakePodgcRepo) DeleteFailedPods(_ context.Context, namespace string) (int, error) {
	f.failedCalls = append(f.failedCalls, namespace)
	if err := f.failedErr[namespace]; err != nil {
		return 0, err
	}
	return f.failedN[namespace], nil
}

func (f *fakePodgcRepo) DeleteOrphanRunServices(_ context.Context, namespace string) (int, error) {
	f.orphanCalls = append(f.orphanCalls, namespace)
	if err := f.orphanErr[namespace]; err != nil {
		return 0, err
	}
	return f.orphanN[namespace], nil
}

func TestSweepDeletesPodsAndOrphanServicesWithLogs(t *testing.T) {
	repo := &fakePodgcRepo{
		projects: []repositories.Project{{ID: 1, Name: "shop"}, {ID: 2, Name: "blog"}},
		envs: map[int64][]repositories.Environment{
			1: {{Name: "prod", Namespace: "luncur-shop"}, {Name: "dev", Namespace: "luncur-shop-dev"}},
			2: {{Name: "prod", Namespace: "luncur-blog"}},
		},
		failedN: map[string]int{"luncur-shop": 2, "luncur-blog": 1},
		orphanN: map[string]int{"luncur-shop-dev": 1},
	}
	var logs []string
	svc := NewService(Dependencies{
		Repository: repo,
		Logf:       func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	})
	svc.Sweep(context.Background())

	if want := []string{"luncur-shop", "luncur-shop-dev", "luncur-blog"}; !reflect.DeepEqual(repo.failedCalls, want) {
		t.Fatalf("failedCalls = %v, want %v", repo.failedCalls, want)
	}
	if !reflect.DeepEqual(repo.orphanCalls, []string{"luncur-shop", "luncur-shop-dev", "luncur-blog"}) {
		t.Fatalf("orphanCalls = %v", repo.orphanCalls)
	}
	wantLogs := []string{
		"gc failed pods: deleted 2 dead pod(s) in luncur-shop",
		"gc run services: deleted 1 leaked run Service(s) in luncur-shop-dev",
		"gc failed pods: deleted 1 dead pod(s) in luncur-blog",
	}
	if !reflect.DeepEqual(logs, wantLogs) {
		t.Fatalf("logs = %v, want %v", logs, wantLogs)
	}
}

func TestSweepContinuesPastErrorsAndLogs(t *testing.T) {
	podErr := errors.New("pod delete failed")
	orphanErr := errors.New("orphan delete failed")
	repo := &fakePodgcRepo{
		projects: []repositories.Project{{ID: 1, Name: "shop"}, {ID: 2, Name: "blog"}},
		envs: map[int64][]repositories.Environment{
			1: {{Name: "prod", Namespace: "luncur-shop"}, {Name: "dev", Namespace: "luncur-shop-dev"}},
			2: {{Name: "prod", Namespace: "luncur-blog"}},
		},
		envErr:    map[int64]error{2: errors.New("db down")},
		failedErr: map[string]error{"luncur-shop": podErr},
		orphanErr: map[string]error{"luncur-shop-dev": orphanErr},
	}
	var logs []string
	svc := NewService(Dependencies{
		Repository: repo,
		Logf:       func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	})
	svc.Sweep(context.Background())

	// Failed pod error skips orphan cleanup for that env but moves on.
	if !reflect.DeepEqual(repo.orphanCalls, []string{"luncur-shop-dev"}) {
		t.Fatalf("orphanCalls = %v", repo.orphanCalls)
	}
	wantLogs := []string{
		"gc failed pods: shop/prod: pod delete failed",
		"gc run services: shop/dev: orphan delete failed",
		"gc failed pods: list environments for blog: db down",
	}
	if !reflect.DeepEqual(logs, wantLogs) {
		t.Fatalf("logs = %v, want %v", logs, wantLogs)
	}
}

func TestSweepListProjectsError(t *testing.T) {
	var logs []string
	svc := NewService(Dependencies{
		Repository: &fakePodgcRepo{projectsErr: errors.New("boom")},
		Logf:       func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	})
	svc.Sweep(context.Background())
	if !reflect.DeepEqual(logs, []string{"gc failed pods: list projects: boom"}) {
		t.Fatalf("logs = %v", logs)
	}
}

func TestRunHourlyStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	NewService(Dependencies{Repository: &fakePodgcRepo{}}).RunHourly(ctx)
}

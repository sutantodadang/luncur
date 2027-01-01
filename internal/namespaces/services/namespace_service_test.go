package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/namespaces/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeNamespaceRepo struct {
	repositories.Repository
	env        store.Environment
	envErr     error
	project    store.Project
	projectErr error
}

func (f *fakeNamespaceRepo) GetEnvironmentByID(context.Context, int64) (store.Environment, error) {
	return f.env, f.envErr
}

func (f *fakeNamespaceRepo) GetProjectByID(context.Context, int64) (store.Project, error) {
	return f.project, f.projectErr
}

func TestAppNamespaceAndEnvironment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := &fakeNamespaceRepo{
		env:     store.Environment{ID: 7, ProjectID: 1, Namespace: "luncur-waku-develop"},
		project: store.Project{ID: 1, Namespace: "luncur-waku"},
	}
	svc := NewService(repo)

	ns, err := svc.AppNamespace(ctx, store.App{ProjectID: 1, EnvironmentID: 7})
	if err != nil || ns != "luncur-waku-develop" {
		t.Fatalf("env namespace = (%q, %v), want develop namespace", ns, err)
	}
	ns, err = svc.AppNamespace(ctx, store.App{ProjectID: 1})
	if err != nil || ns != "luncur-waku" {
		t.Fatalf("project namespace = (%q, %v), want project namespace", ns, err)
	}

	env, err := svc.AppEnvironment(ctx, store.App{ProjectID: 1, EnvironmentID: 7})
	if err != nil || env.ID != 7 || env.Namespace != "luncur-waku-develop" {
		t.Fatalf("app environment = (%+v, %v), want env 7", env, err)
	}
	env, err = svc.AppEnvironment(ctx, store.App{ProjectID: 1})
	if err != nil || env.ProjectID != 1 || env.Namespace != "luncur-waku" {
		t.Fatalf("fallback environment = (%+v, %v), want project fallback", env, err)
	}
}

func TestAddonNamespace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := &fakeNamespaceRepo{
		env:     store.Environment{ID: 7, Namespace: "env-ns"},
		project: store.Project{ID: 1, Namespace: "proj-ns"},
	}
	svc := NewService(repo)

	if ns, err := svc.AddonNamespace(ctx, store.Addon{ProjectID: 1, EnvironmentID: 7}); err != nil || ns != "env-ns" {
		t.Fatalf("env namespace = (%q, %v), want env-ns", ns, err)
	}
	if ns, err := svc.AddonNamespace(ctx, store.Addon{ProjectID: 1}); err != nil || ns != "proj-ns" {
		t.Fatalf("project namespace = (%q, %v), want proj-ns", ns, err)
	}
}

func TestNamespaceErrorsPropagate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	envErr := errors.New("env missing")
	projErr := errors.New("project missing")

	svc := NewService(&fakeNamespaceRepo{envErr: envErr})
	if _, err := svc.AppNamespace(ctx, store.App{EnvironmentID: 7}); !errors.Is(err, envErr) {
		t.Fatalf("AppNamespace env err = %v, want %v", err, envErr)
	}
	if _, err := svc.AppEnvironment(ctx, store.App{EnvironmentID: 7}); !errors.Is(err, envErr) {
		t.Fatalf("AppEnvironment env err = %v, want %v", err, envErr)
	}
	if _, err := svc.AddonNamespace(ctx, store.Addon{EnvironmentID: 7}); !errors.Is(err, envErr) {
		t.Fatalf("AddonNamespace env err = %v, want %v", err, envErr)
	}

	svc = NewService(&fakeNamespaceRepo{projectErr: projErr})
	if _, err := svc.AppNamespace(ctx, store.App{ProjectID: 1}); !errors.Is(err, projErr) {
		t.Fatalf("AppNamespace project err = %v, want %v", err, projErr)
	}
	if _, err := svc.AppEnvironment(ctx, store.App{ProjectID: 1}); !errors.Is(err, projErr) {
		t.Fatalf("AppEnvironment project err = %v, want %v", err, projErr)
	}
	if _, err := svc.AddonNamespace(ctx, store.Addon{ProjectID: 1}); !errors.Is(err, projErr) {
		t.Fatalf("AddonNamespace project err = %v, want %v", err, projErr)
	}
}

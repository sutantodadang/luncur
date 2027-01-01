package services

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/sutantodadang/luncur/internal/mlflowproxy/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeMLflowProxyRepo struct {
	projects        []store.Project
	listErr         error
	members         map[[2]int64]bool
	memberErr       error
	membershipCalls int
	addons          map[string]store.Addon
	addonErr        error
}

func (f *fakeMLflowProxyRepo) ListProjects(context.Context) ([]store.Project, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.projects, nil
}

func (f *fakeMLflowProxyRepo) IsMember(_ context.Context, projectID, userID int64) (bool, error) {
	f.membershipCalls++
	if f.memberErr != nil {
		return false, f.memberErr
	}
	return f.members[[2]int64{projectID, userID}], nil
}

func (f *fakeMLflowProxyRepo) GetAddon(_ context.Context, _ int64, name string) (store.Addon, error) {
	if f.addonErr != nil {
		return store.Addon{}, f.addonErr
	}
	if ad, ok := f.addons[name]; ok {
		return ad, nil
	}
	return store.Addon{}, repositories.ErrNotFound
}

func newMLflowServiceFixture(repo *fakeMLflowProxyRepo) (*MLflowProxyService, *[]string) {
	nsCalls := []string{}
	return NewService(Dependencies{
		Repository: repo,
		AddonNamespace: func(_ context.Context, ad store.Addon) (string, error) {
			nsCalls = append(nsCalls, ad.Name)
			return "env-ns", nil
		},
	}), &nsCalls
}

func TestResolveAdminAndMembershipPolicy(t *testing.T) {
	repo := &fakeMLflowProxyRepo{
		projects: []store.Project{{ID: 1, Name: "proj", Namespace: "proj-ns"}},
		members:  map[[2]int64]bool{{1, 7}: true},
		addons: map[string]store.Addon{
			"track1": {ID: 2, ProjectID: 1, Name: "track1", Type: "mlflow"},
		},
	}
	svc, nsCalls := newMLflowServiceFixture(repo)

	target, err := svc.Resolve(context.Background(), "proj-ns", "track1", store.User{ID: 99, Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if target.String() != "http://addon-track1.env-ns:5000" {
		t.Fatalf("target = %s", target)
	}
	if repo.membershipCalls != 0 {
		t.Fatalf("admin membership calls = %d", repo.membershipCalls)
	}
	if len(*nsCalls) != 1 || (*nsCalls)[0] != "track1" {
		t.Fatalf("namespace calls = %v", *nsCalls)
	}

	if _, err := svc.Resolve(context.Background(), "proj-ns", "track1", store.User{ID: 7}); err != nil {
		t.Fatalf("member resolve failed: %v", err)
	}
	if repo.membershipCalls != 1 {
		t.Fatalf("member membership calls = %d", repo.membershipCalls)
	}

	if _, err := svc.Resolve(context.Background(), "proj-ns", "track1", store.User{ID: 8}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-member err = %v", err)
	}
	repo.memberErr = errors.New("membership lookup failed")
	if _, err := svc.Resolve(context.Background(), "proj-ns", "track1", store.User{ID: 8}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("membership error err = %v", err)
	}
}

func TestResolveNotFoundAndInternalErrors(t *testing.T) {
	repo := &fakeMLflowProxyRepo{
		projects: []store.Project{{ID: 1, Name: "proj", Namespace: "proj-ns"}},
		addons: map[string]store.Addon{
			"track1": {ID: 2, ProjectID: 1, Name: "track1", Type: "mlflow"},
			"pg":     {ID: 3, ProjectID: 1, Name: "pg", Type: "postgres"},
		},
	}
	svc, _ := newMLflowServiceFixture(repo)
	admin := store.User{ID: 1, Role: "admin"}

	if _, err := svc.Resolve(context.Background(), "other-ns", "track1", admin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown namespace err = %v", err)
	}
	if _, err := svc.Resolve(context.Background(), "proj-ns", "missing", admin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing addon err = %v", err)
	}
	if _, err := svc.Resolve(context.Background(), "proj-ns", "pg", admin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong addon type err = %v", err)
	}

	repo.listErr = errors.New("db down")
	if _, err := svc.Resolve(context.Background(), "proj-ns", "track1", admin); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("list error err = %v", err)
	}
	repo.listErr = nil
	repo.addonErr = errors.New("db broken")
	if _, err := svc.Resolve(context.Background(), "proj-ns", "track1", admin); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("addon error err = %v", err)
	}

	nsErrSvc := NewService(Dependencies{
		Repository: repo,
		AddonNamespace: func(context.Context, store.Addon) (string, error) {
			return "", errors.New("no namespace")
		},
	})
	if _, err := nsErrSvc.Resolve(context.Background(), "proj-ns", "track1", admin); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("namespace error err = %v", err)
	}

	noHookSvc := NewService(Dependencies{Repository: repo})
	if _, err := noHookSvc.Resolve(context.Background(), "proj-ns", "track1", admin); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("missing namespace hook err = %v", err)
	}
}

func TestProxyTargetAndHook(t *testing.T) {
	target := ProxyTarget("ns", store.Addon{Name: "track1"})
	if target.String() != "http://addon-track1.ns:5000" {
		t.Fatalf("target = %s", target)
	}

	custom := &url.URL{Scheme: "http", Host: "backend:8080"}
	var gotNS string
	var gotAddon store.Addon
	repo := &fakeMLflowProxyRepo{
		projects: []store.Project{{ID: 1, Name: "proj", Namespace: "proj-ns"}},
		addons:   map[string]store.Addon{"track1": {ID: 2, ProjectID: 1, Name: "track1", Type: "mlflow"}},
	}
	svc := NewService(Dependencies{
		Repository: repo,
		AddonNamespace: func(context.Context, store.Addon) (string, error) {
			return "env-ns", nil
		},
		ProxyTargetFn: func(ns string, ad store.Addon) *url.URL {
			gotNS, gotAddon = ns, ad
			return custom
		},
	})
	got, err := svc.Resolve(context.Background(), "proj-ns", "track1", store.User{Role: "admin"})
	if err != nil || got != custom {
		t.Fatalf("hook target = %v err = %v", got, err)
	}
	if gotNS != "env-ns" || gotAddon.Name != "track1" {
		t.Fatalf("hook args = (%q, %+v)", gotNS, gotAddon)
	}
}

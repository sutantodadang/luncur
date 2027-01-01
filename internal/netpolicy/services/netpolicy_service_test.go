package services

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/sutantodadang/luncur/internal/netpolicy/repositories"
)

type fakeNetpolicyRepo struct {
	settings   map[string]string
	settingErr error

	projects    []repositories.Project
	projectsErr error
	project     repositories.Project
	projectErr  error

	envs   map[int64][]string
	envErr error

	ensureErr error
	secretErr error
	applyErr  error
	removeErr error

	ensured         []string
	secretAccess    []string
	applied         []string
	appliedSeimbang []bool
	removed         []string
}

func (f *fakeNetpolicyRepo) GetSetting(_ context.Context, key string) (string, error) {
	if f.settingErr != nil {
		return "", f.settingErr
	}
	v, ok := f.settings[key]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}

func (f *fakeNetpolicyRepo) GetProject(_ context.Context, id int64) (repositories.Project, error) {
	if f.projectErr != nil {
		return repositories.Project{}, f.projectErr
	}
	if f.project.ID != id {
		return repositories.Project{}, errors.New("not found")
	}
	return f.project, nil
}

func (f *fakeNetpolicyRepo) ListProjects(_ context.Context) ([]repositories.Project, error) {
	if f.projectsErr != nil {
		return nil, f.projectsErr
	}
	return f.projects, nil
}

func (f *fakeNetpolicyRepo) ListEnvironmentNamespaces(_ context.Context, projectID int64) ([]string, error) {
	if f.envErr != nil {
		return nil, f.envErr
	}
	return f.envs[projectID], nil
}

func (f *fakeNetpolicyRepo) EnsureNamespace(_ context.Context, namespace string) error {
	if f.ensureErr != nil {
		return f.ensureErr
	}
	f.ensured = append(f.ensured, namespace)
	return nil
}

func (f *fakeNetpolicyRepo) EnsureSeimbangSecretAccess(_ context.Context, namespace string) error {
	if f.secretErr != nil {
		return f.secretErr
	}
	f.secretAccess = append(f.secretAccess, namespace)
	return nil
}

func (f *fakeNetpolicyRepo) ApplyIsolation(_ context.Context, namespace string, seimbang bool) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.applied = append(f.applied, namespace)
	f.appliedSeimbang = append(f.appliedSeimbang, seimbang)
	return nil
}

func (f *fakeNetpolicyRepo) RemoveIsolation(_ context.Context, namespace string) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	f.removed = append(f.removed, namespace)
	return nil
}

func TestIsolationOn(t *testing.T) {
	svc := NewService(Dependencies{Repository: &fakeNetpolicyRepo{settings: map[string]string{"network_isolation": "on"}}})
	if !svc.IsolationOn(context.Background()) {
		t.Fatal("on setting read as off")
	}
	svc = NewService(Dependencies{Repository: &fakeNetpolicyRepo{settings: map[string]string{"network_isolation": "off"}}})
	if svc.IsolationOn(context.Background()) {
		t.Fatal("off setting read as on")
	}
	svc = NewService(Dependencies{Repository: &fakeNetpolicyRepo{settingErr: errors.New("boom")}})
	if svc.IsolationOn(context.Background()) {
		t.Fatal("setting read error must default to off")
	}
}

func TestEnsureNamespaceAppliesIsolationAndSeimbangAccess(t *testing.T) {
	repo := &fakeNetpolicyRepo{settings: map[string]string{"network_isolation": "on"}}
	svc := NewService(Dependencies{
		Repository:   repo,
		UsesSeimbang: func(context.Context) bool { return true },
	})
	if err := svc.EnsureNamespace(context.Background(), "luncur-demo"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repo.ensured, []string{"luncur-demo"}) {
		t.Fatalf("ensured = %v", repo.ensured)
	}
	if !reflect.DeepEqual(repo.secretAccess, []string{"luncur-demo"}) {
		t.Fatalf("secretAccess = %v", repo.secretAccess)
	}
	if !reflect.DeepEqual(repo.applied, []string{"luncur-demo"}) || !reflect.DeepEqual(repo.appliedSeimbang, []bool{true}) {
		t.Fatalf("applied = %v seimbang = %v", repo.applied, repo.appliedSeimbang)
	}
}

func TestEnsureNamespaceSkipsIsolationWhenOffButGrantsSeimbang(t *testing.T) {
	repo := &fakeNetpolicyRepo{settings: map[string]string{"network_isolation": "off"}}
	svc := NewService(Dependencies{
		Repository:   repo,
		UsesSeimbang: func(context.Context) bool { return true },
	})
	if err := svc.EnsureNamespace(context.Background(), "luncur-demo"); err != nil {
		t.Fatal(err)
	}
	if len(repo.applied) != 0 {
		t.Fatalf("isolation applied when off: %v", repo.applied)
	}
	if !reflect.DeepEqual(repo.secretAccess, []string{"luncur-demo"}) {
		t.Fatalf("secretAccess = %v", repo.secretAccess)
	}
}

func TestEnsureNamespaceAppliesIsolationWithoutSeimbang(t *testing.T) {
	repo := &fakeNetpolicyRepo{settings: map[string]string{"network_isolation": "on"}}
	svc := NewService(Dependencies{
		Repository:   repo,
		UsesSeimbang: func(context.Context) bool { return false },
	})
	if err := svc.EnsureNamespace(context.Background(), "luncur-demo"); err != nil {
		t.Fatal(err)
	}
	if len(repo.secretAccess) != 0 {
		t.Fatalf("secret access granted without seimbang: %v", repo.secretAccess)
	}
	if !reflect.DeepEqual(repo.appliedSeimbang, []bool{false}) {
		t.Fatalf("appliedSeimbang = %v", repo.appliedSeimbang)
	}
}

func TestEnsureNamespaceStopsOnErrors(t *testing.T) {
	ensureErr := errors.New("ensure failed")
	repo := &fakeNetpolicyRepo{
		settings:  map[string]string{"network_isolation": "on"},
		ensureErr: ensureErr,
	}
	svc := NewService(Dependencies{
		Repository:   repo,
		UsesSeimbang: func(context.Context) bool { return true },
	})
	if err := svc.EnsureNamespace(context.Background(), "luncur-demo"); !errors.Is(err, ensureErr) {
		t.Fatalf("ensure err = %v", err)
	}
	if len(repo.secretAccess) != 0 || len(repo.applied) != 0 {
		t.Fatalf("continued after ensure error: secret=%v applied=%v", repo.secretAccess, repo.applied)
	}

	secretErr := errors.New("secret failed")
	repo = &fakeNetpolicyRepo{
		settings:  map[string]string{"network_isolation": "on"},
		secretErr: secretErr,
	}
	svc = NewService(Dependencies{
		Repository:   repo,
		UsesSeimbang: func(context.Context) bool { return true },
	})
	if err := svc.EnsureNamespace(context.Background(), "luncur-demo"); !errors.Is(err, secretErr) {
		t.Fatalf("secret err = %v", err)
	}
	if len(repo.applied) != 0 {
		t.Fatalf("continued after secret error: applied=%v", repo.applied)
	}
}

func TestEnsureProjectNamespaceDelegates(t *testing.T) {
	repo := &fakeNetpolicyRepo{settings: map[string]string{"network_isolation": "on"}}
	svc := NewService(Dependencies{
		Repository:   repo,
		UsesSeimbang: func(context.Context) bool { return false },
	})
	if err := svc.EnsureProjectNamespace(context.Background(), "luncur-demo"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repo.ensured, []string{"luncur-demo"}) || !reflect.DeepEqual(repo.applied, []string{"luncur-demo"}) {
		t.Fatalf("ensured=%v applied=%v", repo.ensured, repo.applied)
	}
}

func TestApplyEnvQuotas(t *testing.T) {
	type gpuCall struct {
		ns     string
		n      int64
		create bool
	}
	type projectCall struct {
		ns       string
		cpu, mem int64
		create   bool
	}
	var gpuCalls []gpuCall
	var projectCalls []projectCall
	repo := &fakeNetpolicyRepo{
		project: repositories.Project{ID: 7, GPUQuota: 2, CPUQuotaMilli: 1500, MemQuotaMB: 2048},
	}
	svc := NewService(Dependencies{
		Repository: repo,
		SyncGPUQuotaIn: func(_ context.Context, ns string, n int64, create bool) error {
			gpuCalls = append(gpuCalls, gpuCall{ns, n, create})
			return nil
		},
		SyncProjectQuotaIn: func(_ context.Context, ns string, cpu, mem int64, create bool) error {
			projectCalls = append(projectCalls, projectCall{ns, cpu, mem, create})
			return nil
		},
	})
	if err := svc.ApplyEnvQuotas(context.Background(), repositories.Environment{ProjectID: 7, Namespace: "luncur-demo-develop"}); err != nil {
		t.Fatal(err)
	}
	if len(gpuCalls) != 1 || gpuCalls[0] != (gpuCall{"luncur-demo-develop", 2, false}) {
		t.Fatalf("gpu calls = %+v", gpuCalls)
	}
	if len(projectCalls) != 1 || projectCalls[0] != (projectCall{"luncur-demo-develop", 1500, 2048, false}) {
		t.Fatalf("project calls = %+v", projectCalls)
	}

	// No project id and unset budgets are no-ops.
	gpuCalls, projectCalls = nil, nil
	if err := svc.ApplyEnvQuotas(context.Background(), repositories.Environment{Namespace: "x"}); err != nil {
		t.Fatal(err)
	}
	repo.project = repositories.Project{ID: 7}
	if err := svc.ApplyEnvQuotas(context.Background(), repositories.Environment{ProjectID: 7, Namespace: "x"}); err != nil {
		t.Fatal(err)
	}
	if len(gpuCalls) != 0 || len(projectCalls) != 0 {
		t.Fatalf("unexpected quota syncs: gpu=%+v project=%+v", gpuCalls, projectCalls)
	}

	repo.projectErr = errors.New("db down")
	if err := svc.ApplyEnvQuotas(context.Background(), repositories.Environment{ProjectID: 7, Namespace: "x"}); err == nil || !strings.Contains(err.Error(), "get project 7") {
		t.Fatalf("get project err = %v", err)
	}

	gpuErr := errors.New("gpu sync failed")
	repo.projectErr = nil
	repo.project = repositories.Project{ID: 7, GPUQuota: 1, CPUQuotaMilli: 1}
	svc = NewService(Dependencies{
		Repository: repo,
		SyncGPUQuotaIn: func(context.Context, string, int64, bool) error {
			return gpuErr
		},
	})
	if err := svc.ApplyEnvQuotas(context.Background(), repositories.Environment{ProjectID: 7, Namespace: "x"}); !errors.Is(err, gpuErr) {
		t.Fatalf("gpu sync err = %v", err)
	}
}

func TestEnsureEnvNamespaceEnsuresThenAppliesQuotas(t *testing.T) {
	var order []string
	repo := &fakeNetpolicyRepo{
		settings: map[string]string{"network_isolation": "off"},
		project:  repositories.Project{ID: 3, GPUQuota: 1},
	}
	svc := NewService(Dependencies{
		Repository: repo,
		SyncGPUQuotaIn: func(context.Context, string, int64, bool) error {
			order = append(order, "quota")
			return nil
		},
	})
	repo.ensured = nil
	if err := svc.EnsureEnvNamespace(context.Background(), repositories.Environment{ProjectID: 3, Namespace: "luncur-demo-dev"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repo.ensured, []string{"luncur-demo-dev"}) || !reflect.DeepEqual(order, []string{"quota"}) {
		t.Fatalf("ensured=%v order=%v", repo.ensured, order)
	}
}

func TestNetworkIsolationChangedSkipsWithoutKube(t *testing.T) {
	repo := &fakeNetpolicyRepo{projects: []repositories.Project{{ID: 1, Name: "p", Namespace: "ns"}}}
	svc := NewService(Dependencies{
		Repository:    repo,
		KubeAvailable: func() bool { return false },
	})
	if err := svc.NetworkIsolationChanged(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.applied) != 0 || len(repo.removed) != 0 {
		t.Fatalf("touched cluster without kube: applied=%v removed=%v", repo.applied, repo.removed)
	}
}

func TestNetworkIsolationChangedFansOutToAllEnvNamespaces(t *testing.T) {
	repo := &fakeNetpolicyRepo{
		settings: map[string]string{"network_isolation": "on"},
		projects: []repositories.Project{
			{ID: 1, Name: "shop", Namespace: "luncur-shop"},
		},
		envs: map[int64][]string{
			1: {"luncur-shop", "luncur-shop-develop", "luncur-shop-staging"},
		},
	}
	svc := NewService(Dependencies{
		Repository:    repo,
		KubeAvailable: func() bool { return true },
		UsesSeimbang:  func(context.Context) bool { return true },
	})
	if err := svc.NetworkIsolationChanged(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"luncur-shop", "luncur-shop-develop", "luncur-shop-staging"}
	if !reflect.DeepEqual(repo.applied, want) {
		t.Fatalf("applied = %v, want %v", repo.applied, want)
	}
	if !reflect.DeepEqual(repo.appliedSeimbang, []bool{true, true, true}) {
		t.Fatalf("appliedSeimbang = %v", repo.appliedSeimbang)
	}

	repo.settings["network_isolation"] = "off"
	repo.applied = nil
	repo.appliedSeimbang = nil
	if err := svc.NetworkIsolationChanged(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repo.removed, want) {
		t.Fatalf("removed = %v, want %v", repo.removed, want)
	}
	if len(repo.applied) != 0 {
		t.Fatalf("applied while off: %v", repo.applied)
	}
}

func TestNetworkIsolationChangedContinuesAndReportsFirstError(t *testing.T) {
	envErr := errors.New("env listing failed")
	applyErr := errors.New("apply failed")
	notFound := apierrors.NewNotFound(schema.GroupResource{Resource: "networkpolicies"}, "luncur-isolation")
	repo := &fakeNetpolicyRepo{
		settings: map[string]string{"network_isolation": "on"},
		projects: []repositories.Project{
			{ID: 1, Name: "bad-envs", Namespace: "luncur-a"},
			{ID: 2, Name: "bad-apply", Namespace: "luncur-b"},
		},
		envs: map[int64][]string{
			1: {"luncur-a-dev"},
			2: {"luncur-b-dev"},
		},
		envErr: envErr,
	}
	svc := NewService(Dependencies{
		Repository:    repo,
		KubeAvailable: func() bool { return true },
	})
	err := svc.NetworkIsolationChanged(context.Background())
	if !errors.Is(err, envErr) || !strings.Contains(err.Error(), "project bad-envs") {
		t.Fatalf("first error = %v", err)
	}
	if len(repo.applied) != 0 {
		t.Fatalf("applied after env list failure: %v", repo.applied)
	}

	repo.envErr = nil
	repo.applyErr = applyErr
	err = svc.NetworkIsolationChanged(context.Background())
	if !errors.Is(err, applyErr) || !strings.Contains(err.Error(), "project bad-envs (luncur-a)") {
		t.Fatalf("apply error = %v", err)
	}

	// NotFound is skipped and does not become the reported error.
	repo.applyErr = notFound
	repo.projects = []repositories.Project{{ID: 3, Name: "missing", Namespace: "luncur-c"}}
	repo.envs = nil
	if err := svc.NetworkIsolationChanged(context.Background()); err != nil {
		t.Fatalf("notfound should be skipped, got %v", err)
	}
}

func TestNetworkIsolationChangedListProjectsError(t *testing.T) {
	listErr := errors.New("db down")
	repo := &fakeNetpolicyRepo{projectsErr: listErr}
	svc := NewService(Dependencies{
		Repository:    repo,
		KubeAvailable: func() bool { return true },
	})
	err := svc.NetworkIsolationChanged(context.Background())
	if !errors.Is(err, listErr) || !strings.Contains(err.Error(), "list projects") {
		t.Fatalf("list projects err = %v", err)
	}
}

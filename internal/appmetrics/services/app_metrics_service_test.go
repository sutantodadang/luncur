package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/appmetrics/repositories"
)

type fakeMetricsRepo struct {
	deploys  int64
	projects []repositories.Project
	apps     map[int64][]repositories.App
	envs     map[int64]repositories.Environment
	countErr error
}

func (f *fakeMetricsRepo) CountDeployments(context.Context, int64) (int64, error) {
	return f.deploys, f.countErr
}
func (f *fakeMetricsRepo) ListProjects(context.Context) ([]repositories.Project, error) {
	return f.projects, nil
}
func (f *fakeMetricsRepo) ListApps(_ context.Context, id int64) ([]repositories.App, error) {
	return f.apps[id], nil
}
func (f *fakeMetricsRepo) EnvironmentByID(_ context.Context, id int64) (repositories.Environment, error) {
	return f.envs[id], nil
}
func (f *fakeMetricsRepo) Setting(context.Context, string) (string, error) {
	return "", repositories.ErrSettingMissing
}

type fakeKubeMetrics struct {
	sample  repositories.MetricsSample
	ok      bool
	ready   int64
	desired int64
}

func (f *fakeKubeMetrics) AppMetrics(context.Context, string, string) (repositories.MetricsSample, bool) {
	return f.sample, f.ok
}
func (f *fakeKubeMetrics) DeploymentStatus(context.Context, string, string) (int64, int64, error) {
	return f.ready, f.desired, nil
}

func TestAppMetricsServiceAppAndScrape(t *testing.T) {
	repo := &fakeMetricsRepo{
		deploys:  3,
		projects: []repositories.Project{{ID: 1, Name: "shop"}},
		apps:     map[int64][]repositories.App{1: {{ID: 2, Name: "web", EnvironmentID: 3}}},
		envs:     map[int64]repositories.Environment{3: {Namespace: "luncur-shop"}},
	}
	kube := &fakeKubeMetrics{sample: repositories.MetricsSample{CPUMillicores: 120, MemoryMiB: 64, Pods: 2}, ok: true, ready: 2, desired: 2}
	svc := NewAppMetricsService(repo, kube)
	m, err := svc.AppMetrics(context.Background(), "luncur-shop", "web", 2)
	if err != nil || !m.Available || m.CPUMillicores != 120 || m.MemoryMiB != 64 || m.Pods != 2 || m.ReadyReplicas != 2 || m.DesiredReplicas != 2 || m.DeployCount != 3 {
		t.Fatalf("metrics = %+v err=%v", m, err)
	}
	text, err := svc.Scrape(context.Background())
	if err != nil || !strings.Contains(text, "# TYPE luncur_app_deploys_total counter") ||
		!strings.Contains(text, `luncur_app_cpu_millicores{project="shop",app="web"} 120`) ||
		!strings.Contains(text, `luncur_app_replicas_desired{project="shop",app="web"} 2`) {
		t.Fatalf("scrape = %q err=%v", text, err)
	}
	repo.countErr = errors.New("db down")
	if _, err := svc.AppMetrics(context.Background(), "ns", "web", 2); err == nil {
		t.Fatal("expected count error")
	}
	svc = NewAppMetricsService(repo, nil)
	repo.countErr = nil
	if m, err := svc.AppMetrics(context.Background(), "ns", "web", 2); err != nil || m.Available || m.DeployCount != 3 {
		t.Fatalf("no kube = %+v err=%v", m, err)
	}
}

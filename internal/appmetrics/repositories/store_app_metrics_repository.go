package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/store"
)

type StoreMetricsRepository struct {
	store *store.Store
}

func NewStoreMetricsRepository(st *store.Store) *StoreMetricsRepository {
	return &StoreMetricsRepository{store: st}
}

func (r *StoreMetricsRepository) CountDeployments(ctx context.Context, appID int64) (int64, error) {
	return r.store.CountDeployments(appID)
}

func (r *StoreMetricsRepository) ListProjects(ctx context.Context) ([]Project, error) {
	list, err := r.store.ListProjects()
	if err != nil {
		return nil, err
	}
	out := make([]Project, len(list))
	for i, p := range list {
		out[i] = Project{ID: p.ID, Name: p.Name}
	}
	return out, nil
}

func (r *StoreMetricsRepository) ListApps(ctx context.Context, projectID int64) ([]App, error) {
	list, err := r.store.ListApps(projectID)
	if err != nil {
		return nil, err
	}
	out := make([]App, len(list))
	for i, a := range list {
		out[i] = App{ID: a.ID, Name: a.Name, EnvironmentID: a.EnvironmentID}
	}
	return out, nil
}

func (r *StoreMetricsRepository) EnvironmentByID(ctx context.Context, id int64) (Environment, error) {
	env, err := r.store.GetEnvironmentByID(id)
	if err != nil {
		return Environment{}, err
	}
	return Environment{Namespace: env.Namespace}, nil
}

func (r *StoreMetricsRepository) Setting(ctx context.Context, key string) (string, error) {
	v, err := r.store.GetSetting(key)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrSettingMissing
	}
	return v, err
}

// KubeMetricsAdapter adapts kube.Client metrics/status reads.
type KubeMetricsAdapter struct {
	client *kube.Client
}

func NewKubeMetricsAdapter(client *kube.Client) *KubeMetricsAdapter {
	return &KubeMetricsAdapter{client: client}
}

func (a *KubeMetricsAdapter) AppMetrics(ctx context.Context, namespace, app string) (MetricsSample, bool) {
	m, ok := a.client.AppMetrics(ctx, namespace, app)
	if !ok {
		return MetricsSample{}, false
	}
	return MetricsSample{CPUMillicores: m.CPUMilli, MemoryMiB: m.MemoryMiB, Pods: m.Pods}, true
}

func (a *KubeMetricsAdapter) DeploymentStatus(ctx context.Context, namespace, name string) (int64, int64, error) {
	ready, desired, err := a.client.DeploymentStatus(ctx, namespace, name)
	if err == nil && (ready > 0 || desired > 0) {
		return ready, desired, nil
	}
	nready, ndesired, nerr := a.client.DeploymentStatus(ctx, namespace, "native-"+name)
	if nerr == nil && (nready > 0 || ndesired > 0) {
		return nready, ndesired, nil
	}
	return ready, desired, err
}

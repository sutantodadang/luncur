package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

type StoreQuotaRepository struct {
	store    *store.Store
	kube     *kube.Client
	ensureNS func(ctx context.Context, namespace string) error
}

func NewStoreQuotaRepository(st *store.Store, kc *kube.Client, ensureNS func(context.Context, string) error) *StoreQuotaRepository {
	return &StoreQuotaRepository{store: st, kube: kc, ensureNS: ensureNS}
}

func (r *StoreQuotaRepository) SetProjectGPUQuota(_ context.Context, projectID, quota int64) error {
	return r.store.SetProjectGPUQuota(projectID, quota)
}

func (r *StoreQuotaRepository) SetProjectResourceQuota(_ context.Context, projectID, cpuMilli, memMB int64) error {
	return r.store.SetProjectResourceQuota(projectID, cpuMilli, memMB)
}

func (r *StoreQuotaRepository) ListEnvironmentNamespaces(_ context.Context, projectID int64) ([]string, error) {
	envs, err := r.store.ListEnvironments(projectID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(envs))
	for _, e := range envs {
		if e.Namespace != "" {
			out = append(out, e.Namespace)
		}
	}
	return out, nil
}

func (r *StoreQuotaRepository) SumProjectGPURequests(_ context.Context, projectID int64) (int64, error) {
	return r.store.SumProjectGPURequests(projectID)
}

func (r *StoreQuotaRepository) EnsureNamespace(ctx context.Context, namespace string) error {
	if r.ensureNS == nil {
		return nil
	}
	return r.ensureNS(ctx, namespace)
}

func (r *StoreQuotaRepository) DeleteObject(ctx context.Context, namespace, kind, name string) error {
	return r.kube.DeleteObject(ctx, namespace, kind, name)
}

func (r *StoreQuotaRepository) Apply(ctx context.Context, namespace string, objects []render.Object) error {
	return r.kube.Apply(ctx, namespace, objects)
}

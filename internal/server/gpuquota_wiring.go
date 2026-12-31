package server

import (
	"context"

	gpuquotarepositories "github.com/sutantodadang/luncur/internal/gpuquota/repositories"
	gpuquotaservices "github.com/sutantodadang/luncur/internal/gpuquota/services"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newGPUQuotaService(st *store.Store, kc *kube.Client) gpuquotaservices.Service {
	return gpuquotaservices.NewService(gpuquotaservices.Dependencies{
		Repository:    gpuquotarepositories.NewStoreQuotaRepository(st, kc, s.ensureNamespace),
		KubeAvailable: func() bool { return s.kube != nil },
	})
}

func quotaProject(p store.Project) gpuquotarepositories.Project {
	return gpuquotarepositories.Project{ID: p.ID, Name: p.Name, Namespace: p.Namespace, GPUQuota: p.GPUQuota}
}

func (s *server) setGPUQuota(ctx context.Context, p store.Project, n int64) error {
	return s.gpuQuota.SetGPUQuota(ctx, quotaProject(p), n)
}

func (s *server) setProjectQuota(ctx context.Context, p store.Project, cpuMilli, memMB int64) error {
	return s.gpuQuota.SetProjectQuota(ctx, quotaProject(p), cpuMilli, memMB)
}

func (s *server) validateGPUBudget(p store.Project, addGPUs int64) error {
	return s.gpuQuota.ValidateGPUBudget(context.Background(), quotaProject(p), addGPUs)
}

func (s *server) projectEnvNamespaces(p store.Project) ([]string, error) {
	return s.gpuQuota.ProjectEnvNamespaces(context.Background(), quotaProject(p))
}

func (s *server) syncGPUQuotaIn(ctx context.Context, ns string, n int64, create bool) error {
	return s.gpuQuota.SyncGPUQuotaIn(ctx, ns, n, create)
}

func (s *server) syncProjectQuotaIn(ctx context.Context, ns string, cpuMilli, memMB int64, create bool) error {
	return s.gpuQuota.SyncProjectQuotaIn(ctx, ns, cpuMilli, memMB, create)
}

func gpuEffReplicas(kind string, replicas int) int64 {
	return gpuquotaservices.EffReplicas(kind, replicas)
}

package server

import (
	"context"

	"github.com/sutantodadang/luncur/internal/kube"
	netpolicyrepositories "github.com/sutantodadang/luncur/internal/netpolicy/repositories"
	netpolservices "github.com/sutantodadang/luncur/internal/netpolicy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newNetpolicyService(st *store.Store, kc *kube.Client) netpolservices.Service {
	return netpolservices.NewService(netpolservices.Dependencies{
		Repository:    netpolicyrepositories.NewStoreNetpolicyRepository(st, kc),
		KubeAvailable: func() bool { return s.kube != nil },
		UsesSeimbang:  func(ctx context.Context) bool { return s.usesSeimbangGateway() },
		SyncGPUQuotaIn: func(ctx context.Context, ns string, n int64, create bool) error {
			return s.syncGPUQuotaIn(ctx, ns, n, create)
		},
		SyncProjectQuotaIn: func(ctx context.Context, ns string, cpuMilli, memMB int64, create bool) error {
			return s.syncProjectQuotaIn(ctx, ns, cpuMilli, memMB, create)
		},
	})
}

func (s *server) netpolicyService() netpolservices.Service {
	if s.netpolicy == nil {
		s.netpolicy = s.newNetpolicyService(s.st, s.kube)
	}
	return s.netpolicy
}

func (s *server) isolationOn() bool {
	return s.netpolicyService().IsolationOn(context.Background())
}

func (s *server) ensureNamespace(ctx context.Context, namespace string) error {
	return s.netpolicyService().EnsureNamespace(ctx, namespace)
}

func (s *server) ensureProjectNamespace(ctx context.Context, namespace string) error {
	return s.netpolicyService().EnsureProjectNamespace(ctx, namespace)
}

func (s *server) ensureEnvNamespace(ctx context.Context, env store.Environment) error {
	return s.netpolicyService().EnsureEnvNamespace(ctx, netpolicyrepositories.Environment{
		ProjectID: env.ProjectID,
		Namespace: env.Namespace,
	})
}

func (s *server) applyEnvQuotas(ctx context.Context, env store.Environment) error {
	return s.netpolicyService().ApplyEnvQuotas(ctx, netpolicyrepositories.Environment{
		ProjectID: env.ProjectID,
		Namespace: env.Namespace,
	})
}

func (s *server) networkIsolationChanged(ctx context.Context) error {
	return s.netpolicyService().NetworkIsolationChanged(ctx)
}

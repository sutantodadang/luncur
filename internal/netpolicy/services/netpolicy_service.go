// Package services contains namespace isolation policy and namespace ensure orchestration.
package services

import (
	"context"
	"fmt"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/netpolicy/repositories"
)

type Dependencies struct {
	Repository         repositories.Repository
	KubeAvailable      func() bool
	UsesSeimbang       func(ctx context.Context) bool
	SyncGPUQuotaIn     func(ctx context.Context, namespace string, n int64, create bool) error
	SyncProjectQuotaIn func(ctx context.Context, namespace string, cpuMilli, memMB int64, create bool) error
}

type Service interface {
	IsolationOn(ctx context.Context) bool
	EnsureNamespace(ctx context.Context, namespace string) error
	EnsureProjectNamespace(ctx context.Context, namespace string) error
	EnsureEnvNamespace(ctx context.Context, env repositories.Environment) error
	ApplyEnvQuotas(ctx context.Context, env repositories.Environment) error
	NetworkIsolationChanged(ctx context.Context) error
}

type NetpolicyService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *NetpolicyService {
	return &NetpolicyService{deps: deps}
}

func (s *NetpolicyService) IsolationOn(ctx context.Context) bool {
	v, err := s.deps.Repository.GetSetting(ctx, "network_isolation")
	if err != nil {
		return false
	}
	return v == "on"
}

func (s *NetpolicyService) usesSeimbang(ctx context.Context) bool {
	return s.deps.UsesSeimbang != nil && s.deps.UsesSeimbang(ctx)
}

func (s *NetpolicyService) EnsureNamespace(ctx context.Context, namespace string) error {
	if err := s.deps.Repository.EnsureNamespace(ctx, namespace); err != nil {
		return err
	}
	if s.usesSeimbang(ctx) {
		if err := s.deps.Repository.EnsureSeimbangSecretAccess(ctx, namespace); err != nil {
			return err
		}
	}
	if s.IsolationOn(ctx) {
		return s.deps.Repository.ApplyIsolation(ctx, namespace, s.usesSeimbang(ctx))
	}
	return nil
}

func (s *NetpolicyService) EnsureProjectNamespace(ctx context.Context, namespace string) error {
	return s.EnsureNamespace(ctx, namespace)
}

func (s *NetpolicyService) EnsureEnvNamespace(ctx context.Context, env repositories.Environment) error {
	if err := s.EnsureNamespace(ctx, env.Namespace); err != nil {
		return err
	}
	return s.ApplyEnvQuotas(ctx, env)
}

func (s *NetpolicyService) ApplyEnvQuotas(ctx context.Context, env repositories.Environment) error {
	if env.ProjectID == 0 {
		return nil
	}
	p, err := s.deps.Repository.GetProject(ctx, env.ProjectID)
	if err != nil {
		return fmt.Errorf("get project %d: %w", env.ProjectID, err)
	}
	if p.GPUQuota > 0 {
		if err := s.deps.SyncGPUQuotaIn(ctx, env.Namespace, p.GPUQuota, false); err != nil {
			return err
		}
	}
	if p.CPUQuotaMilli > 0 || p.MemQuotaMB > 0 {
		if err := s.deps.SyncProjectQuotaIn(ctx, env.Namespace, p.CPUQuotaMilli, p.MemQuotaMB, false); err != nil {
			return err
		}
	}
	return nil
}

func (s *NetpolicyService) NetworkIsolationChanged(ctx context.Context) error {
	if s.deps.KubeAvailable != nil && !s.deps.KubeAvailable() {
		return nil
	}
	on := s.IsolationOn(ctx)
	projects, err := s.deps.Repository.ListProjects(ctx)
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	var firstErr error
	for _, p := range projects {
		nss, err := s.projectEnvNamespaces(ctx, p)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("project %s: %w", p.Name, err)
			}
			continue
		}
		for _, ns := range nss {
			var applyErr error
			if on {
				applyErr = s.deps.Repository.ApplyIsolation(ctx, ns, s.usesSeimbang(ctx))
			} else {
				applyErr = s.deps.Repository.RemoveIsolation(ctx, ns)
			}
			if applyErr != nil && !kube.IsNotFound(applyErr) {
				if firstErr == nil {
					firstErr = fmt.Errorf("project %s (%s): %w", p.Name, ns, applyErr)
				}
			}
		}
	}
	return firstErr
}

func (s *NetpolicyService) projectEnvNamespaces(ctx context.Context, p repositories.Project) ([]string, error) {
	envNS, err := s.deps.Repository.ListEnvironmentNamespaces(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	out := []string{p.Namespace}
	seen := map[string]bool{p.Namespace: true}
	for _, ns := range envNS {
		if !seen[ns] {
			seen[ns] = true
			out = append(out, ns)
		}
	}
	return out, nil
}

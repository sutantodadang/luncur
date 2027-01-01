// Package services contains project GPU/CPU/memory quota policy and cluster sync.
package services

import (
	"context"
	"fmt"
	"log"

	"github.com/sutantodadang/luncur/internal/gpu"
	"github.com/sutantodadang/luncur/internal/gpuquota/repositories"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
)

type KubeError struct{ Err error }

func (e *KubeError) Error() string { return e.Err.Error() }
func (e *KubeError) Unwrap() error { return e.Err }

type Dependencies struct {
	Repository    repositories.Repository
	KubeAvailable func() bool
}

type Service interface {
	SetGPUQuota(ctx context.Context, p repositories.Project, n int64) error
	SetProjectQuota(ctx context.Context, p repositories.Project, cpuMilli, memMB int64) error
	ValidateGPUBudget(ctx context.Context, p repositories.Project, addGPUs int64) error
	ProjectEnvNamespaces(ctx context.Context, p repositories.Project) ([]string, error)
	SyncGPUQuotaIn(ctx context.Context, namespace string, n int64, create bool) error
	SyncProjectQuotaIn(ctx context.Context, namespace string, cpuMilli, memMB int64, create bool) error
}

type QuotaService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *QuotaService {
	return &QuotaService{deps: deps}
}

func (s *QuotaService) ProjectEnvNamespaces(ctx context.Context, p repositories.Project) ([]string, error) {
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

func (s *QuotaService) SyncGPUQuotaIn(ctx context.Context, ns string, n int64, create bool) error {
	if n <= 0 {
		if err := s.deps.Repository.DeleteObject(ctx, ns, "ResourceQuota", gpu.QuotaObjectName); err != nil {
			log.Printf("delete gpu quota in %s: %v", ns, err)
		}
		return nil
	}
	obj, err := gpu.QuotaObject(ns, n)
	if err != nil {
		return err
	}
	if create {
		if err := s.deps.Repository.EnsureNamespace(ctx, ns); err != nil {
			return err
		}
	}
	if err := s.deps.Repository.Apply(ctx, ns, []render.Object{obj}); err != nil && (create || !kube.IsNotFound(err)) {
		return err
	}
	return nil
}

func (s *QuotaService) SyncProjectQuotaIn(ctx context.Context, ns string, cpuMilli, memMB int64, create bool) error {
	if cpuMilli <= 0 && memMB <= 0 {
		if err := s.deps.Repository.DeleteObject(ctx, ns, "ResourceQuota", render.ProjectQuotaName); err != nil {
			log.Printf("delete project quota in %s: %v", ns, err)
		}
		if err := s.deps.Repository.DeleteObject(ctx, ns, "LimitRange", render.LimitRangeName); err != nil {
			log.Printf("delete project limitrange in %s: %v", ns, err)
		}
		return nil
	}
	objs, err := render.ProjectQuotaObjects(ns, cpuMilli, memMB)
	if err != nil {
		return err
	}
	if create {
		if err := s.deps.Repository.EnsureNamespace(ctx, ns); err != nil {
			return err
		}
	}
	if err := s.deps.Repository.Apply(ctx, ns, objs); err != nil && (create || !kube.IsNotFound(err)) {
		return err
	}
	return nil
}

func (s *QuotaService) SetGPUQuota(ctx context.Context, p repositories.Project, n int64) error {
	if err := s.deps.Repository.SetProjectGPUQuota(ctx, p.ID, n); err != nil {
		return err
	}
	if s.deps.KubeAvailable == nil || !s.deps.KubeAvailable() {
		return nil
	}
	nss, err := s.ProjectEnvNamespaces(ctx, p)
	if err != nil {
		return &KubeError{Err: err}
	}
	for _, ns := range nss {
		if err := s.SyncGPUQuotaIn(ctx, ns, n, ns == p.Namespace); err != nil {
			return &KubeError{Err: err}
		}
	}
	return nil
}

func (s *QuotaService) SetProjectQuota(ctx context.Context, p repositories.Project, cpuMilli, memMB int64) error {
	if err := s.deps.Repository.SetProjectResourceQuota(ctx, p.ID, cpuMilli, memMB); err != nil {
		return err
	}
	if s.deps.KubeAvailable == nil || !s.deps.KubeAvailable() {
		return nil
	}
	nss, err := s.ProjectEnvNamespaces(ctx, p)
	if err != nil {
		return &KubeError{Err: err}
	}
	for _, ns := range nss {
		if err := s.SyncProjectQuotaIn(ctx, ns, cpuMilli, memMB, ns == p.Namespace); err != nil {
			return &KubeError{Err: err}
		}
	}
	return nil
}

func (s *QuotaService) ValidateGPUBudget(ctx context.Context, p repositories.Project, addGPUs int64) error {
	if addGPUs <= 0 || p.GPUQuota <= 0 {
		return nil
	}
	sum, err := s.deps.Repository.SumProjectGPURequests(ctx, p.ID)
	if err != nil {
		return fmt.Errorf("gpu budget check: %w", err)
	}
	if sum+addGPUs > p.GPUQuota {
		return fmt.Errorf("project GPU budget is %d, this change needs %d more (already planned: %d) - raise the quota or free GPUs", p.GPUQuota, addGPUs, sum)
	}
	return nil
}

func EffReplicas(kind string, replicas int) int64 {
	if kind == "cron" || replicas < 1 {
		return 1
	}
	return int64(replicas)
}

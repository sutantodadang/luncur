// Package repositories defines project quota persistence and cluster sync contracts.
package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/render"
)

type Project struct {
	ID        int64
	Name      string
	Namespace string
	GPUQuota  int64
}

type Repository interface {
	SetProjectGPUQuota(ctx context.Context, projectID, quota int64) error
	SetProjectResourceQuota(ctx context.Context, projectID, cpuMilli, memMB int64) error
	ListEnvironmentNamespaces(ctx context.Context, projectID int64) ([]string, error)
	SumProjectGPURequests(ctx context.Context, projectID int64) (int64, error)
	EnsureNamespace(ctx context.Context, namespace string) error
	DeleteObject(ctx context.Context, namespace, kind, name string) error
	Apply(ctx context.Context, namespace string, objects []render.Object) error
}

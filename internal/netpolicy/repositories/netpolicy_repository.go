// Package repositories defines namespace isolation persistence and cluster contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrKubeUnavailable = errors.New("kubernetes is not configured")

type Project struct {
	ID            int64
	Name          string
	Namespace     string
	GPUQuota      int64
	CPUQuotaMilli int64
	MemQuotaMB    int64
}

type Environment struct {
	ProjectID int64
	Namespace string
}

type Repository interface {
	GetSetting(ctx context.Context, key string) (string, error)
	GetProject(ctx context.Context, id int64) (Project, error)
	ListProjects(ctx context.Context) ([]Project, error)
	ListEnvironmentNamespaces(ctx context.Context, projectID int64) ([]string, error)
	EnsureNamespace(ctx context.Context, namespace string) error
	EnsureSeimbangSecretAccess(ctx context.Context, namespace string) error
	ApplyIsolation(ctx context.Context, namespace string, seimbang bool) error
	RemoveIsolation(ctx context.Context, namespace string) error
}

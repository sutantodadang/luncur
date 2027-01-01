// Package repositories defines project/environment listing and dead pod cleanup contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrKubeUnavailable = errors.New("kubernetes is not configured")

type Project struct {
	ID   int64
	Name string
}

type Environment struct {
	Name      string
	Namespace string
}

type Repository interface {
	ListProjects(ctx context.Context) ([]Project, error)
	ListEnvironments(ctx context.Context, projectID int64) ([]Environment, error)
	DeleteFailedPods(ctx context.Context, namespace string) (int, error)
	DeleteOrphanRunServices(ctx context.Context, namespace string) (int, error)
}

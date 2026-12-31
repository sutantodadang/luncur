// Package repositories defines app-metrics read contracts and providers.
package repositories

import (
	"context"
	"errors"
)

var ErrSettingMissing = errors.New("setting not found")

type Project struct {
	ID   int64
	Name string
}

type Environment struct {
	Namespace string
}

type App struct {
	ID            int64
	Name          string
	EnvironmentID int64
}

type MetricsSample struct {
	CPUMillicores int64
	MemoryMiB     int64
	Pods          int
}

type DataRepository interface {
	CountDeployments(ctx context.Context, appID int64) (int64, error)
	ListProjects(ctx context.Context) ([]Project, error)
	ListApps(ctx context.Context, projectID int64) ([]App, error)
	EnvironmentByID(ctx context.Context, id int64) (Environment, error)
	Setting(ctx context.Context, key string) (string, error)
}

type KubeMetrics interface {
	AppMetrics(ctx context.Context, namespace, app string) (MetricsSample, bool)
	DeploymentStatus(ctx context.Context, namespace, name string) (ready, desired int64, err error)
}

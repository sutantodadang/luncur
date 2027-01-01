// Package repositories defines environment-copy persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

type Project struct {
	ID   int64
	Name string
}

type Environment struct {
	ID        int64
	ProjectID int64
	Name      string
	Namespace string
}

type App struct {
	ID         int64
	Name       string
	Port       int
	Kind       string
	Schedule   string
	Replicas   int
	CPUMilli   int64
	MemoryMB   int64
	HealthPath string
	Internal   bool
	GPUCount   int64
	InjectS3   bool
	SourceType string
	GitURL     string
	GitBranch  string
}

type Repository interface {
	GetEnvironment(ctx context.Context, projectID int64, name string) (Environment, error)
	ListAppsInEnv(ctx context.Context, envID int64) ([]App, error)
	GetAppInEnv(ctx context.Context, envID int64, name string) (App, error)
	CreateAppInEnv(ctx context.Context, envID int64, name string, port int, kind, schedule string) (App, error)
	SetReplicas(ctx context.Context, appID int64, replicas int) error
	SetResources(ctx context.Context, appID int64, cpuMilli, memoryMB int64) error
	SetHealthPath(ctx context.Context, appID int64, path string) error
	SetInternal(ctx context.Context, appID int64, internal bool) error
	SetGPU(ctx context.Context, appID int64, gpu int64) error
	SetInjectS3(ctx context.Context, appID int64, inject bool) error
	SetAppGitSource(ctx context.Context, appID int64, url, branch string) error
	ListEnv(ctx context.Context, appID int64) (map[string][]byte, error)
	ReplaceEnv(ctx context.Context, appID int64, vars map[string][]byte) error
	CopyAppPolicy(ctx context.Context, fromAppID, toAppID int64) error
}

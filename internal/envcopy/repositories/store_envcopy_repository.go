package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreEnvCopyRepository struct {
	store *store.Store
}

func NewStoreEnvCopyRepository(st *store.Store) *StoreEnvCopyRepository {
	return &StoreEnvCopyRepository{store: st}
}

func mapErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func mapApp(a store.App) App {
	return App{
		ID: a.ID, Name: a.Name, Port: a.Port, Kind: a.Kind, Schedule: a.Schedule,
		Replicas: a.Replicas, CPUMilli: a.CPUMilli, MemoryMB: a.MemoryMB, HealthPath: a.HealthPath,
		Internal: a.Internal, GPUCount: a.GPUCount, InjectS3: a.InjectS3,
		SourceType: a.SourceType, GitURL: a.GitURL, GitBranch: a.GitBranch,
	}
}

func (r *StoreEnvCopyRepository) GetEnvironment(_ context.Context, projectID int64, name string) (Environment, error) {
	e, err := r.store.GetEnvironment(projectID, name)
	if err != nil {
		return Environment{}, mapErr(err)
	}
	return Environment{ID: e.ID, ProjectID: e.ProjectID, Name: e.Name, Namespace: e.Namespace}, nil
}

func (r *StoreEnvCopyRepository) ListAppsInEnv(_ context.Context, envID int64) ([]App, error) {
	list, err := r.store.ListAppsInEnv(envID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]App, len(list))
	for i, a := range list {
		out[i] = mapApp(a)
	}
	return out, nil
}

func (r *StoreEnvCopyRepository) GetAppInEnv(_ context.Context, envID int64, name string) (App, error) {
	a, err := r.store.GetAppInEnv(envID, name)
	if err != nil {
		return App{}, mapErr(err)
	}
	return mapApp(a), nil
}

func (r *StoreEnvCopyRepository) CreateAppInEnv(_ context.Context, envID int64, name string, port int, kind, schedule string) (App, error) {
	a, err := r.store.CreateAppInEnv(envID, name, port, kind, schedule)
	if err != nil {
		return App{}, mapErr(err)
	}
	return mapApp(a), nil
}

func (r *StoreEnvCopyRepository) SetReplicas(_ context.Context, appID int64, replicas int) error {
	return r.store.SetReplicas(appID, replicas)
}

func (r *StoreEnvCopyRepository) SetResources(_ context.Context, appID int64, cpuMilli, memoryMB int64) error {
	return r.store.SetResources(appID, cpuMilli, memoryMB)
}

func (r *StoreEnvCopyRepository) SetHealthPath(_ context.Context, appID int64, path string) error {
	return r.store.SetHealthPath(appID, path)
}

func (r *StoreEnvCopyRepository) SetInternal(_ context.Context, appID int64, internal bool) error {
	return r.store.SetInternal(appID, internal)
}

func (r *StoreEnvCopyRepository) SetGPU(_ context.Context, appID int64, gpu int64) error {
	return r.store.SetGPU(appID, gpu)
}

func (r *StoreEnvCopyRepository) SetInjectS3(_ context.Context, appID int64, inject bool) error {
	return r.store.SetInjectS3(appID, inject)
}

func (r *StoreEnvCopyRepository) SetAppGitSource(_ context.Context, appID int64, url, branch string) error {
	return r.store.SetAppGitSource(appID, url, branch)
}

func (r *StoreEnvCopyRepository) ListEnv(_ context.Context, appID int64) (map[string][]byte, error) {
	return r.store.ListEnv(appID)
}

func (r *StoreEnvCopyRepository) ReplaceEnv(_ context.Context, appID int64, vars map[string][]byte) error {
	return r.store.ReplaceEnv(appID, vars)
}

func (r *StoreEnvCopyRepository) CopyAppPolicy(_ context.Context, fromAppID, toAppID int64) error {
	return r.store.CopyAppPolicy(fromAppID, toAppID)
}

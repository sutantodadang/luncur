// Package repositories defines preview environment persistence and kube contracts.
package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type Repository interface {
	SetProjectWebhookSecret(ctx context.Context, projectID int64, sealed []byte) error
	GetProject(ctx context.Context, name string) (store.Project, error)
	GetProjectByID(ctx context.Context, id int64) (store.Project, error)
	ListProjects(ctx context.Context) ([]store.Project, error)
	ListEnvironments(ctx context.Context, projectID int64) ([]store.Environment, error)
	GetEnvironment(ctx context.Context, projectID int64, name string) (store.Environment, error)
	CreateEnvironment(ctx context.Context, projectID int64, name, kind, base string) (store.Environment, error)
	SetEnvironmentSourceBranch(ctx context.Context, envID int64, branch string) error
	ListAppsInEnv(ctx context.Context, envID int64) ([]store.App, error)
	GetAppInEnv(ctx context.Context, envID int64, name string) (store.App, error)
	CreateAppInEnv(ctx context.Context, envID int64, name string, port int, kind, schedule string) (store.App, error)
	SetReplicas(ctx context.Context, appID int64, replicas int) error
	SetResources(ctx context.Context, appID int64, cpuMilli, memoryMB int64) error
	SetHealthPath(ctx context.Context, appID int64, path string) error
	CopyAppPolicy(ctx context.Context, fromAppID, toAppID int64) error
	SetInternal(ctx context.Context, appID int64, internal bool) error
	SetGPU(ctx context.Context, appID int64, gpu int64) error
	SetInjectS3(ctx context.Context, appID int64, inject bool) error
	SetAppGitSource(ctx context.Context, appID int64, url, branch string) error
	ListEnv(ctx context.Context, appID int64) (map[string][]byte, error)
	SetEnv(ctx context.Context, appID int64, key string, val []byte) error
	TouchEnvironment(ctx context.Context, envID int64) error
	AddonsForEnv(ctx context.Context, envID int64) ([]store.Addon, error)
	AppsForAddon(ctx context.Context, addonID int64) ([]store.App, error)
	DeleteAddon(ctx context.Context, id int64) error
	DeleteApp(ctx context.Context, id int64) error
	DeleteEnvironment(ctx context.Context, id int64) error
	AttachAddon(ctx context.Context, addonID, appID int64) error
	GetSetting(ctx context.Context, key string) (string, error)
}

type StorePreviewRepository struct {
	store *store.Store
}

func NewStorePreviewRepository(st *store.Store) *StorePreviewRepository {
	return &StorePreviewRepository{store: st}
}

func (r *StorePreviewRepository) SetProjectWebhookSecret(_ context.Context, id int64, sealed []byte) error {
	return r.store.SetProjectWebhookSecret(id, sealed)
}
func (r *StorePreviewRepository) GetProject(_ context.Context, name string) (store.Project, error) {
	return r.store.GetProject(name)
}
func (r *StorePreviewRepository) GetProjectByID(_ context.Context, id int64) (store.Project, error) {
	return r.store.GetProjectByID(id)
}
func (r *StorePreviewRepository) ListProjects(context.Context) ([]store.Project, error) {
	return r.store.ListProjects()
}
func (r *StorePreviewRepository) ListEnvironments(_ context.Context, projectID int64) ([]store.Environment, error) {
	return r.store.ListEnvironments(projectID)
}
func (r *StorePreviewRepository) GetEnvironment(_ context.Context, projectID int64, name string) (store.Environment, error) {
	return r.store.GetEnvironment(projectID, name)
}
func (r *StorePreviewRepository) CreateEnvironment(_ context.Context, projectID int64, name, kind, base string) (store.Environment, error) {
	return r.store.CreateEnvironment(projectID, name, kind, base)
}
func (r *StorePreviewRepository) SetEnvironmentSourceBranch(_ context.Context, envID int64, branch string) error {
	return r.store.SetEnvironmentSourceBranch(envID, branch)
}
func (r *StorePreviewRepository) ListAppsInEnv(_ context.Context, envID int64) ([]store.App, error) {
	return r.store.ListAppsInEnv(envID)
}
func (r *StorePreviewRepository) GetAppInEnv(_ context.Context, envID int64, name string) (store.App, error) {
	return r.store.GetAppInEnv(envID, name)
}
func (r *StorePreviewRepository) CreateAppInEnv(_ context.Context, envID int64, name string, port int, kind, schedule string) (store.App, error) {
	return r.store.CreateAppInEnv(envID, name, port, kind, schedule)
}
func (r *StorePreviewRepository) SetReplicas(_ context.Context, appID int64, replicas int) error {
	return r.store.SetReplicas(appID, replicas)
}
func (r *StorePreviewRepository) SetResources(_ context.Context, appID int64, cpu, mem int64) error {
	return r.store.SetResources(appID, cpu, mem)
}
func (r *StorePreviewRepository) SetHealthPath(_ context.Context, appID int64, path string) error {
	return r.store.SetHealthPath(appID, path)
}
func (r *StorePreviewRepository) CopyAppPolicy(_ context.Context, from, to int64) error {
	return r.store.CopyAppPolicy(from, to)
}
func (r *StorePreviewRepository) SetInternal(_ context.Context, appID int64, v bool) error {
	return r.store.SetInternal(appID, v)
}
func (r *StorePreviewRepository) SetGPU(_ context.Context, appID, gpu int64) error {
	return r.store.SetGPU(appID, gpu)
}
func (r *StorePreviewRepository) SetInjectS3(_ context.Context, appID int64, v bool) error {
	return r.store.SetInjectS3(appID, v)
}
func (r *StorePreviewRepository) SetAppGitSource(_ context.Context, appID int64, url, branch string) error {
	return r.store.SetAppGitSource(appID, url, branch)
}
func (r *StorePreviewRepository) ListEnv(_ context.Context, appID int64) (map[string][]byte, error) {
	return r.store.ListEnv(appID)
}
func (r *StorePreviewRepository) SetEnv(_ context.Context, appID int64, key string, val []byte) error {
	return r.store.SetEnv(appID, key, val)
}
func (r *StorePreviewRepository) TouchEnvironment(_ context.Context, envID int64) error {
	return r.store.TouchEnvironment(envID)
}
func (r *StorePreviewRepository) AddonsForEnv(_ context.Context, envID int64) ([]store.Addon, error) {
	return r.store.AddonsForEnv(envID)
}
func (r *StorePreviewRepository) AppsForAddon(_ context.Context, addonID int64) ([]store.App, error) {
	return r.store.AppsForAddon(addonID)
}
func (r *StorePreviewRepository) DeleteAddon(_ context.Context, id int64) error {
	return r.store.DeleteAddon(id)
}
func (r *StorePreviewRepository) DeleteApp(_ context.Context, id int64) error {
	return r.store.DeleteApp(id)
}
func (r *StorePreviewRepository) DeleteEnvironment(_ context.Context, id int64) error {
	return r.store.DeleteEnvironment(id)
}
func (r *StorePreviewRepository) AttachAddon(_ context.Context, addonID, appID int64) error {
	return r.store.AttachAddon(addonID, appID)
}
func (r *StorePreviewRepository) GetSetting(_ context.Context, key string) (string, error) {
	return r.store.GetSetting(key)
}

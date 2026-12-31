package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/store"
)

type StorePodgcRepository struct {
	store *store.Store
	kube  *kube.Client
}

func NewStorePodgcRepository(st *store.Store, kc *kube.Client) *StorePodgcRepository {
	return &StorePodgcRepository{store: st, kube: kc}
}

func (r *StorePodgcRepository) ListProjects(_ context.Context) ([]Project, error) {
	projects, err := r.store.ListProjects()
	if err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(projects))
	for _, p := range projects {
		out = append(out, Project{ID: p.ID, Name: p.Name})
	}
	return out, nil
}

func (r *StorePodgcRepository) ListEnvironments(_ context.Context, projectID int64) ([]Environment, error) {
	envs, err := r.store.ListEnvironments(projectID)
	if err != nil {
		return nil, err
	}
	out := make([]Environment, 0, len(envs))
	for _, env := range envs {
		out = append(out, Environment{Name: env.Name, Namespace: env.Namespace})
	}
	return out, nil
}

func (r *StorePodgcRepository) DeleteFailedPods(ctx context.Context, namespace string) (int, error) {
	if r.kube == nil {
		return 0, ErrKubeUnavailable
	}
	return r.kube.DeleteFailedPods(ctx, namespace)
}

func (r *StorePodgcRepository) DeleteOrphanRunServices(ctx context.Context, namespace string) (int, error) {
	if r.kube == nil {
		return 0, ErrKubeUnavailable
	}
	return r.kube.DeleteOrphanRunServices(ctx, namespace)
}

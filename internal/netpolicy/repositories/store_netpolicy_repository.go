package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/store"
)

type StoreNetpolicyRepository struct {
	store *store.Store
	kube  *kube.Client
}

func NewStoreNetpolicyRepository(st *store.Store, kc *kube.Client) *StoreNetpolicyRepository {
	return &StoreNetpolicyRepository{store: st, kube: kc}
}

func (r *StoreNetpolicyRepository) GetSetting(_ context.Context, key string) (string, error) {
	if r.store == nil {
		return "", store.ErrNotFound
	}
	return r.store.GetSetting(key)
}

func (r *StoreNetpolicyRepository) GetProject(_ context.Context, id int64) (Project, error) {
	p, err := r.store.GetProjectByID(id)
	if err != nil {
		return Project{}, err
	}
	return projectFromStore(p), nil
}

func (r *StoreNetpolicyRepository) ListProjects(_ context.Context) ([]Project, error) {
	projects, err := r.store.ListProjects()
	if err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(projects))
	for _, p := range projects {
		out = append(out, projectFromStore(p))
	}
	return out, nil
}

func (r *StoreNetpolicyRepository) ListEnvironmentNamespaces(_ context.Context, projectID int64) ([]string, error) {
	envs, err := r.store.ListEnvironments(projectID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(envs))
	for _, env := range envs {
		if env.Namespace != "" {
			out = append(out, env.Namespace)
		}
	}
	return out, nil
}

func (r *StoreNetpolicyRepository) EnsureNamespace(ctx context.Context, namespace string) error {
	if r.kube == nil {
		return ErrKubeUnavailable
	}
	return r.kube.EnsureNamespace(ctx, namespace)
}

func (r *StoreNetpolicyRepository) EnsureSeimbangSecretAccess(ctx context.Context, namespace string) error {
	if r.kube == nil {
		return ErrKubeUnavailable
	}
	return r.kube.EnsureSeimbangSecretAccess(ctx, namespace)
}

func (r *StoreNetpolicyRepository) ApplyIsolation(ctx context.Context, namespace string, seimbang bool) error {
	if r.kube == nil {
		return ErrKubeUnavailable
	}
	return r.kube.ApplyIsolation(ctx, namespace, seimbang)
}

func (r *StoreNetpolicyRepository) RemoveIsolation(ctx context.Context, namespace string) error {
	if r.kube == nil {
		return ErrKubeUnavailable
	}
	return r.kube.RemoveIsolation(ctx, namespace)
}

func projectFromStore(p store.Project) Project {
	return Project{
		ID:            p.ID,
		Name:          p.Name,
		Namespace:     p.Namespace,
		GPUQuota:      p.GPUQuota,
		CPUQuotaMilli: p.CPUQuotaMilli,
		MemQuotaMB:    p.MemQuotaMB,
	}
}

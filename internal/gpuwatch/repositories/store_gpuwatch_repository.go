package repositories

import (
	"context"
	"time"

	"github.com/sutantodadang/luncur/internal/gpu"
	"github.com/sutantodadang/luncur/internal/gpucloud"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

type StoreGPUWatchRepository struct {
	store    *store.Store
	kube     *kube.Client
	provider func(name string) (gpucloud.Provider, error)
}

func NewStoreGPUWatchRepository(st *store.Store, kc *kube.Client, provider func(name string) (gpucloud.Provider, error)) *StoreGPUWatchRepository {
	return &StoreGPUWatchRepository{store: st, kube: kc, provider: provider}
}

func (r *StoreGPUWatchRepository) ListNodes(ctx context.Context) ([]Node, error) {
	if r.kube == nil {
		return nil, ErrKubeUnavailable
	}
	nodes, err := r.kube.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, Node{GPU: n.GPU})
	}
	return out, nil
}

func (r *StoreGPUWatchRepository) RenderGPUObjects(namespace string) ([]render.Object, error) {
	return gpu.Objects(namespace)
}

func (r *StoreGPUWatchRepository) ApplyGPUObjects(ctx context.Context, namespace string, objs []render.Object) error {
	if r.kube == nil {
		return ErrKubeUnavailable
	}
	return r.kube.Apply(ctx, namespace, objs)
}

func (r *StoreGPUWatchRepository) GPUBusyNodes(ctx context.Context, pendingGrace time.Duration) (map[string]bool, []string, error) {
	if r.kube == nil {
		return nil, nil, ErrKubeUnavailable
	}
	return r.kube.GPUBusyNodes(ctx, pendingGrace)
}

func (r *StoreGPUWatchRepository) ListGPUInstances(_ context.Context) ([]store.GPUInstance, error) {
	return r.store.ListGPUInstances()
}

func (r *StoreGPUWatchRepository) GetSetting(_ context.Context, key string) (string, error) {
	return r.store.GetSetting(key)
}

func (r *StoreGPUWatchRepository) DestroyGPUInstance(ctx context.Context, g store.GPUInstance) error {
	if r.provider == nil {
		return ErrProviderUnavailable
	}
	prov, err := r.provider(g.Provider)
	if err != nil {
		return err
	}
	return prov.Destroy(ctx, g.ExternalRef)
}

func (r *StoreGPUWatchRepository) MarkGPUInstanceDestroyed(_ context.Context, id int64) error {
	return r.store.MarkGPUInstanceDestroyed(id)
}

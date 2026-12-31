package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

type StoreHardeningRepository struct {
	store *store.Store
	kube  *kube.Client
}

func NewStoreHardeningRepository(st *store.Store, kc *kube.Client) *StoreHardeningRepository {
	return &StoreHardeningRepository{store: st, kube: kc}
}

func (r *StoreHardeningRepository) GetSetting(_ context.Context, key string) (string, error) {
	if r.store == nil {
		return "", store.ErrNotFound
	}
	return r.store.GetSetting(key)
}

func (r *StoreHardeningRepository) GetAppPolicy(_ context.Context, appID int64) (AppPolicy, error) {
	if r.store == nil {
		p := store.DefaultAppPolicy(appID)
		return AppPolicy{Probe: p.Probe, RolloutTimeout: p.RolloutTimeout, Security: p.Security}, nil
	}
	p, err := r.store.GetAppPolicy(appID)
	if err != nil {
		p = store.DefaultAppPolicy(appID)
	}
	return AppPolicy{Probe: p.Probe, RolloutTimeout: p.RolloutTimeout, Security: p.Security}, nil
}

func (r *StoreHardeningRepository) Apply(ctx context.Context, namespace string, objects []render.Object) error {
	if r.kube == nil {
		return nil
	}
	return r.kube.Apply(ctx, namespace, objects)
}

func (r *StoreHardeningRepository) ServerVersionAtLeast(major, minor int) bool {
	if r.kube == nil {
		return false
	}
	return r.kube.ServerVersionAtLeast(major, minor)
}

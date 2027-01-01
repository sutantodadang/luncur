package repositories

import (
	"context"
	"time"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

type StoreGatewayRepository struct {
	store *store.Store
	kube  *kube.Client
}

func NewStoreGatewayRepository(st *store.Store, kc *kube.Client) *StoreGatewayRepository {
	return &StoreGatewayRepository{store: st, kube: kc}
}

func (r *StoreGatewayRepository) GetSetting(_ context.Context, key string) (string, error) {
	if r.store == nil {
		return "", store.ErrNotFound
	}
	return r.store.GetSetting(key)
}

func (r *StoreGatewayRepository) Apply(ctx context.Context, namespace string, objects []render.Object) error {
	if r.kube == nil {
		return ErrKubeUnavailable
	}
	return r.kube.Apply(ctx, namespace, objects)
}

func (r *StoreGatewayRepository) WaitHTTPRoute(ctx context.Context, namespace, name string, poll time.Duration) error {
	if r.kube == nil {
		return ErrKubeUnavailable
	}
	return r.kube.WaitHTTPRoute(ctx, namespace, name, poll)
}

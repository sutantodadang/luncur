package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

type Gateway interface {
	Objects(ctx context.Context, objects []render.Object) ([]render.Object, error)
	Apply(ctx context.Context, namespace string, objects []render.Object) error
}

type StorePanelRepository struct {
	store   *store.Store
	kube    *kube.Client
	gateway Gateway
}

func NewStorePanelRepository(st *store.Store, kc *kube.Client, gateways ...Gateway) *StorePanelRepository {
	var gateway Gateway
	if len(gateways) > 0 {
		gateway = gateways[0]
	}
	return &StorePanelRepository{store: st, kube: kc, gateway: gateway}
}

func (r *StorePanelRepository) PanelCertificate(_ context.Context) (string, Certificate, error) {
	if r.store == nil {
		return "", Certificate{}, store.ErrNotFound
	}
	host, state, err := r.store.PanelCertificate()
	if err != nil {
		return "", Certificate{}, err
	}
	return host, certificateFromStore(state), nil
}

func (r *StorePanelRepository) GetSetting(_ context.Context, key string) (string, error) {
	if r.store == nil {
		return "", store.ErrNotFound
	}
	return r.store.GetSetting(key)
}

func (r *StorePanelRepository) Apply(ctx context.Context, namespace string, objects []render.Object) error {
	if r.kube == nil {
		return ErrKubeUnavailable
	}
	if r.gateway != nil {
		converted, err := r.gateway.Objects(ctx, objects)
		if err != nil {
			return err
		}
		return r.gateway.Apply(ctx, namespace, converted)
	}
	return r.kube.Apply(ctx, namespace, objects)
}

func certificateFromStore(c store.CertificateState) Certificate {
	return Certificate{
		CertStatus:    c.CertStatus,
		CertError:     c.CertError,
		CertExpiresAt: c.CertExpiresAt,
		CertFailures:  c.CertFailures,
		CertRetryAt:   c.CertRetryAt,
	}
}

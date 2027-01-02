package repositories

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

type KubernetesIdentityRepository struct {
	Base *rest.Config
}

func NewKubernetesIdentityRepository(base *rest.Config) *KubernetesIdentityRepository {
	return &KubernetesIdentityRepository{Base: rest.CopyConfig(base)}
}

func callerBearer(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// Client strips server credentials and uses only the caller bearer token.
func (r *KubernetesIdentityRepository) Client(ctx context.Context, rq *http.Request) (dynamic.Interface, error) {
	if rq == nil {
		return nil, fmt.Errorf("missing request")
	}
	token := callerBearer(rq)
	if token == "" {
		return nil, fmt.Errorf("missing bearer credential")
	}
	if r.Base == nil {
		cfg, err := rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("kubernetes config unavailable")
		}
		r.Base = rest.CopyConfig(cfg)
	}
	cfg := rest.CopyConfig(r.Base)
	cfg.BearerToken = token
	cfg.BearerTokenFile = ""
	cfg.Username = ""
	cfg.Password = ""
	cfg.ExecProvider = nil
	cfg.AuthProvider = nil
	if cfg.TLSClientConfig.CertData != nil {
		cfg.TLSClientConfig.CertData = nil
		cfg.TLSClientConfig.KeyData = nil
		cfg.TLSClientConfig.CertFile = ""
		cfg.TLSClientConfig.KeyFile = ""
	}
	return dynamic.NewForConfig(cfg)
}

// Package services contains gateway provider selection, conversion and apply wait policy.
package services

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	netv1 "k8s.io/api/networking/v1"

	"github.com/sutantodadang/luncur/internal/gateway/repositories"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/up"
)

type Dependencies struct {
	Repository repositories.Repository
}

type Service interface {
	UsesSeimbang(ctx context.Context) bool
	Apply(ctx context.Context, namespace string, objects []render.Object) error
	Objects(ctx context.Context, objects []render.Object) ([]render.Object, error)
}

type GatewayService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *GatewayService {
	return &GatewayService{deps: deps}
}

func (s *GatewayService) UsesSeimbang(ctx context.Context) bool {
	provider, _ := s.deps.Repository.GetSetting(ctx, "gateway_provider")
	return provider == "seimbang"
}

func (s *GatewayService) Apply(ctx context.Context, namespace string, objects []render.Object) error {
	if err := s.deps.Repository.Apply(ctx, namespace, objects); err != nil {
		return err
	}
	if !s.UsesSeimbang(ctx) {
		return nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for _, object := range objects {
		if object.Kind != "HTTPRoute" {
			continue
		}
		var meta struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(object.JSON, &meta); err != nil {
			return err
		}
		if meta.Metadata.Name == "" {
			return fmt.Errorf("HTTPRoute has no metadata.name")
		}
		if err := s.deps.Repository.WaitHTTPRoute(waitCtx, namespace, meta.Metadata.Name, 500*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func (s *GatewayService) Objects(ctx context.Context, objects []render.Object) ([]render.Object, error) {
	if !s.UsesSeimbang(ctx) {
		return objects, nil
	}
	out := make([]render.Object, 0, len(objects)+2)
	for _, object := range objects {
		if object.Kind != "Ingress" {
			out = append(out, object)
			continue
		}
		var ingress netv1.Ingress
		if err := json.Unmarshal(object.JSON, &ingress); err != nil {
			return nil, err
		}
		converted, err := up.IngressToGateway(ingress)
		if err != nil {
			return nil, err
		}
		out = append(out, converted...)
	}
	return out, nil
}

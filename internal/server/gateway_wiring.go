package server

import (
	"context"
	"fmt"

	gatewayrepositories "github.com/sutantodadang/luncur/internal/gateway/repositories"
	gatewayservices "github.com/sutantodadang/luncur/internal/gateway/services"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newGatewayService(st *store.Store, kc *kube.Client) gatewayservices.Service {
	return gatewayservices.NewService(gatewayservices.Dependencies{
		Repository: gatewayrepositories.NewStoreGatewayRepository(st, kc),
	})
}

func (s *server) gatewayService() gatewayservices.Service {
	if s.gateway == nil {
		s.gateway = s.newGatewayService(s.st, s.kube)
	}
	return s.gateway
}

func (s *server) usesSeimbangGateway() bool {
	return s.gatewayService().UsesSeimbang(context.Background())
}

func (s *server) applyGatewayObjects(ctx context.Context, namespace string, objects []render.Object) error {
	return s.gatewayService().Apply(ctx, namespace, objects)
}

func (s *server) gatewayObjects(objects []render.Object) ([]render.Object, error) {
	return s.gatewayService().Objects(context.Background(), objects)
}

func (s *server) gatewayRouteObjects(p store.Project, env store.Environment, a store.App, image string) ([]render.Object, error) {
	rendered, err := s.renderApp(p, env, a, image, true)
	if err != nil {
		return nil, err
	}
	objects := make([]render.Object, 0, 2)
	for _, object := range rendered.Objects {
		if object.Kind == "Gateway" || object.Kind == "HTTPRoute" {
			objects = append(objects, object)
		}
	}
	if len(objects) != 2 {
		return nil, fmt.Errorf("app %s did not render Gateway and HTTPRoute", a.Name)
	}
	return objects, nil
}

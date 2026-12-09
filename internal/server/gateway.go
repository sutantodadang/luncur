package server

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	netv1 "k8s.io/api/networking/v1"

	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/up"
)

func (s *server) usesSeimbangGateway() bool {
	provider, _ := s.st.GetSetting("gateway_provider")
	return provider == "seimbang"
}

func (s *server) applyGatewayObjects(ctx context.Context, namespace string, objects []render.Object) error {
	if err := s.kube.Apply(ctx, namespace, objects); err != nil {
		return err
	}
	if !s.usesSeimbangGateway() {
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
		if err := s.kube.WaitHTTPRoute(waitCtx, namespace, meta.Metadata.Name, 500*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) gatewayObjects(objects []render.Object) ([]render.Object, error) {
	if !s.usesSeimbangGateway() {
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

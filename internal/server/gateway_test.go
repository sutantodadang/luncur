package server

import (
	"testing"

	"github.com/sutantodadang/luncur/internal/render"
)

func TestGatewayObjectsUsesStandardGatewayAPIWhenEnabled(t *testing.T) {
	st := newTestStore(t)
	s := &server{st: st}
	if err := st.SetSetting("gateway_provider", "seimbang"); err != nil {
		t.Fatal(err)
	}
	input := render.Object{Kind: "Ingress", JSON: []byte(`{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"api","namespace":"apps"},"spec":{"rules":[{"host":"api.example.test","http":{"paths":[{"path":"/","pathType":"Prefix","backend":{"service":{"name":"api","port":{"number":80}}}}]}}]}}`)}
	objects, err := s.gatewayObjects([]render.Object{input})
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 2 || objects[0].Kind != "Gateway" || objects[1].Kind != "HTTPRoute" {
		t.Fatalf("objects = %#v", objects)
	}
}

func TestGatewayObjectsPreservesIngressModeByDefault(t *testing.T) {
	s := &server{st: newTestStore(t)}
	input := render.Object{Kind: "Ingress", JSON: []byte(`{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"api"}}`)}
	objects, err := s.gatewayObjects([]render.Object{input})
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 1 || objects[0].Kind != "Ingress" {
		t.Fatalf("objects = %#v", objects)
	}
}

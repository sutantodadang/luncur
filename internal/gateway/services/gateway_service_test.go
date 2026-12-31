package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/render"
)

type fakeGatewayRepo struct {
	settings map[string]string
	applied  []render.Object
	waited   []string
	applyErr error
	waitErr  error
}

func (f *fakeGatewayRepo) GetSetting(_ context.Context, key string) (string, error) {
	if v, ok := f.settings[key]; ok {
		return v, nil
	}
	return "", errors.New("not found")
}
func (f *fakeGatewayRepo) Apply(_ context.Context, _ string, objects []render.Object) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.applied = append(f.applied, objects...)
	return nil
}
func (f *fakeGatewayRepo) WaitHTTPRoute(_ context.Context, _, name string, _ time.Duration) error {
	if f.waitErr != nil {
		return f.waitErr
	}
	f.waited = append(f.waited, name)
	return nil
}

func TestGatewayObjectsAndApply(t *testing.T) {
	repo := &fakeGatewayRepo{settings: map[string]string{"gateway_provider": "seimbang"}}
	svc := NewService(Dependencies{Repository: repo})
	ingress := render.Object{Kind: "Ingress", JSON: []byte(`{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"api","namespace":"apps"},"spec":{"rules":[{"host":"api.example.test","http":{"paths":[{"path":"/","pathType":"Prefix","backend":{"service":{"name":"api","port":{"number":80}}}}]}}]}}`)}
	objects, err := svc.Objects(context.Background(), []render.Object{ingress})
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 2 || objects[0].Kind != "Gateway" || objects[1].Kind != "HTTPRoute" {
		t.Fatalf("objects = %#v", objects)
	}
	httpRoute := render.Object{Kind: "HTTPRoute", JSON: []byte(`{"metadata":{"name":"api-route"}}`)}
	if err := svc.Apply(context.Background(), "apps", []render.Object{httpRoute}); err != nil {
		t.Fatal(err)
	}
	if len(repo.applied) != 1 || len(repo.waited) != 1 || repo.waited[0] != "api-route" {
		t.Fatalf("applied=%+v waited=%v", repo.applied, repo.waited)
	}

	repo.settings["gateway_provider"] = "nginx"
	kept, err := svc.Objects(context.Background(), []render.Object{ingress})
	if err != nil || len(kept) != 1 || kept[0].Kind != "Ingress" {
		t.Fatalf("kept=%+v err=%v", kept, err)
	}
	repo.waited = nil
	if err := svc.Apply(context.Background(), "apps", []render.Object{httpRoute}); err != nil || len(repo.waited) != 0 {
		t.Fatalf("non-seimbang wait err=%v waited=%v", err, repo.waited)
	}
	repo.settings["gateway_provider"] = "seimbang"
	repo.waitErr = errors.New("route not ready")
	if err := svc.Apply(context.Background(), "apps", []render.Object{httpRoute}); !errors.Is(err, repo.waitErr) {
		t.Fatalf("wait err = %v", err)
	}
	repo.applyErr = errors.New("apply failed")
	if err := svc.Apply(context.Background(), "apps", nil); !errors.Is(err, repo.applyErr) {
		t.Fatalf("apply err = %v", err)
	}
	if _, err := svc.Objects(context.Background(), []render.Object{{Kind: "Ingress", JSON: []byte(`{`)}}); err == nil {
		t.Fatal("malformed ingress accepted")
	}
}

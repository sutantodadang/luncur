package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestPrepareNativeAppMapsLegacyManifests(t *testing.T) {
	t.Parallel()
	p := store.Project{Name: "demo"}
	env := store.Environment{Name: "production", Namespace: "luncur-demo"}
	a := store.App{Name: "web", Kind: "web", Port: 8080, Replicas: 2, CPUMilli: 250, MemoryMB: 256, HealthPath: "/health"}
	rendered, err := render.Render(render.Input{
		AppName: "web", Namespace: env.Namespace, Image: "registry.example.com/web:1",
		Host: "web.example.com", Port: 8080, Replicas: 2, CPUMilli: 250, MemoryMB: 256,
		HealthPath: "/health", PreStopSleep: 5, Security: "baseline",
		Volumes: []render.Volume{{Name: "data", Path: "/data", SizeGB: 1}},
	}, map[string]string{"APP_ENV": "prod"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := prepareNativeApp(p, env, a, rendered, "deploy-123")
	if err != nil {
		t.Fatal(err)
	}
	spec := res.spec
	if spec.Kind != "web" || spec.Port != 8080 || spec.ServicePort != 80 || spec.DeployStamp != "deploy-123" || spec.SecurityProfile != "baseline" {
		t.Fatalf("unexpected core spec: %+v", spec)
	}
	if len(spec.SecretRefs) != 1 || spec.SecretRefs[0] != "web-env" {
		t.Fatalf("secret refs = %v", spec.SecretRefs)
	}
	if len(spec.VolumeMounts) != 1 || spec.VolumeMounts[0].ClaimName != "web-data" || spec.VolumeMounts[0].MountPath != "/data" {
		t.Fatalf("volume mounts = %+v", spec.VolumeMounts)
	}
	if spec.Resources.Requests["cpu"] != "250m" || spec.Resources.Limits["memory"] != "256Mi" {
		t.Fatalf("resources = %+v", spec.Resources)
	}
	if spec.HealthPath != "/health" || spec.PreStopSleep != 5 || spec.Replicas == nil || *spec.Replicas != 2 {
		t.Fatalf("probes/replicas = %+v", spec)
	}
	seen := map[string]bool{}
	for _, o := range append(append([]render.Object{}, res.support...), res.routes...) {
		seen[o.Kind] = true
	}
	for _, kind := range []string{"Secret", "PersistentVolumeClaim", "Ingress"} {
		if !seen[kind] {
			t.Fatalf("expected %s in support/routes, got %v", kind, seen)
		}
	}
}

func TestUpsertNativeApplicationCreatesAndUpdates(t *testing.T) {
	t.Parallel()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		native.ApplicationGVR: "ApplicationList",
	})
	st := newTestStore(t)
	s := newServer(Deps{Store: st, Kube: kube.NewFromDynamic(dyn)})
	a := store.App{Name: "api", Kind: "web", Port: 8080}
	spec := native.Spec{Image: "nginx:1", Kind: "web", Port: 8080, ServicePort: 80}
	created, err := s.upsertNativeApplication(t.Context(), "luncur-demo", a, spec)
	if err != nil {
		t.Fatal(err)
	}
	if created.GetName() != "api" || created.GetLabels()["luncur.dev/runtime"] != "native" || created.GetAnnotations()[nativeSourceAnnotation] != "luncur-demo/api" {
		t.Fatalf("unexpected created app: %v", created.Object)
	}
	spec.Image = "nginx:2"
	updated, err := s.upsertNativeApplication(t.Context(), "luncur-demo", a, spec)
	if err != nil {
		t.Fatal(err)
	}
	if updated.GetAnnotations()[nativeSourceAnnotation] != "luncur-demo/api" {
		t.Fatalf("source annotation lost: %v", updated.GetAnnotations())
	}
	var got map[string]any
	raw, err := json.Marshal(updated.Object["spec"])
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["image"] != "nginx:2" {
		t.Fatalf("spec image = %v", got["image"])
	}
	obj, err := dyn.Resource(native.ApplicationGVR).Namespace("luncur-demo").Get(t.Context(), "api", metav1.GetOptions{})
	if err != nil || obj.GetName() != "api" {
		t.Fatalf("get app: %v %v", obj, err)
	}
	if obj.GetUID() != "" && strings.TrimSpace(string(obj.GetUID())) == "" {
		t.Fatal("unexpected empty uid")
	}
}

func TestNativeCRDReadyRequiresMatchingSchema(t *testing.T) {
	t.Parallel()
	st := newTestStore(t)
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		nativeCRDGVR: "CustomResourceDefinitionList",
	})
	s := newServer(Deps{Store: st, Kube: kube.NewFromDynamic(dyn)})
	if s.nativeRuntimeAvailable(t.Context()) {
		t.Fatal("absent CRD should disable native runtime")
	}
	crd := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition",
		"metadata": map[string]any{"name": "applications.luncur.dev"},
		"spec":     map[string]any{"group": "luncur.dev", "names": map[string]any{"plural": "applications"}},
	}}
	if _, err := dyn.Resource(nativeCRDGVR).Create(t.Context(), crd, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if s.nativeRuntimeAvailable(t.Context()) {
		t.Fatal("missing Release CRD should keep native runtime disabled")
	}
	rraw, err := native.ReleaseCRDJSON()
	if err != nil {
		t.Fatal(err)
	}
	var rmap map[string]any
	if err := json.Unmarshal(rraw, &rmap); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(nativeCRDGVR).Create(t.Context(), &unstructured.Unstructured{Object: rmap}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if !s.nativeRuntimeAvailable(t.Context()) {
		t.Fatal("matching CRDs should enable native runtime")
	}
}

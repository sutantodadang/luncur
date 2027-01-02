package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/native"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

type fakeProfileAccess struct {
	client dynamic.Interface
	err    error
}

func (f fakeProfileAccess) Authorize(context.Context, *http.Request, authservices.Scope) (dynamic.Interface, error) {
	return f.client, f.err
}

func profileFixtureClient(t *testing.T) *dynamicfake.FakeDynamicClient {
	t.Helper()
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		native.ApplicationGVR: "ApplicationList",
		native.ReleaseGVR:     "ReleaseList",
	})
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.Kind,
		"metadata": map[string]any{"namespace": "tenant-a", "name": "web", "uid": "app-uid", "resourceVersion": "1", "generation": int64(2)},
		"spec":     map[string]any{"image": "nginx:1", "kind": "web", "port": int64(8080)},
		"status":   map[string]any{"phase": "Ready", "observedGeneration": int64(2), "desiredReplicas": int64(1), "availableReplicas": int64(1)},
	}}
	if _, err := client.Resource(native.ApplicationGVR).Namespace("tenant-a").Create(t.Context(), app, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	return client
}

func TestNativeProfileAnonymousUIDoesNotLeakScopes(t *testing.T) {
	handler, err := NewNativeHandler(NativeDeps{
		Access: fakeProfileAccess{err: authservices.ErrUnauthenticated},
		Scopes: []NativeScope{{Project: "secret-project", Environment: "prod", Namespace: "secret-ns"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/", nil))
	if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("anonymous /ui/ = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if strings.Contains(rec.Body.String(), "secret-ns") || strings.Contains(rec.Body.String(), "secret-project") || strings.Contains(rec.Body.String(), `"profile"`) {
		t.Fatalf("anonymous UI leaked metadata: %s", rec.Body.String())
	}
}

func TestNativeProfileDashboardMetricsHealthAndHistory(t *testing.T) {
	client := profileFixtureClient(t)
	handler, err := NewNativeHandler(NativeDeps{
		Access: fakeProfileAccess{client: client},
		Scopes: []NativeScope{{Project: "shop", Environment: "prod", Namespace: "tenant-a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("authorized /ui/ = %d %q: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"shop", "prod", "tenant-a", "web", "Ready", "nginx:1"} {
		if !strings.Contains(body, want) {
			t.Fatalf("dashboard missing %q: %s", want, body)
		}
	}
	for _, path := range []string{"/livez", "/readyz", "/startupz"} {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, rec.Code)
		}
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "luncur_http_requests_total") {
		t.Fatalf("/metrics = %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/native/tenant-a/history", nil))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("disabled history = %d %s, want 501", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/native/tenant-b/applications", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("out-of-scope namespace = %d %s, want 403", rec.Code, rec.Body.String())
	}
}

func TestNativeProfileEventsPublishesInvalidation(t *testing.T) {
	client := profileFixtureClient(t)
	handler, err := NewNativeHandler(NativeDeps{
		Access: fakeProfileAccess{client: client},
		Scopes: []NativeScope{{Namespace: "tenant-a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/native/tenant-a/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events status = %d", resp.StatusCode)
	}
	reader := bufio.NewReader(resp.Body)
	readEvent := func() string {
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("read SSE: %v", err)
			}
			if strings.HasPrefix(line, "event: ") {
				return strings.TrimSpace(strings.TrimPrefix(line, "event: "))
			}
		}
	}
	if got := readEvent(); got != "sync" {
		t.Fatalf("first event = %q, want sync", got)
	}
	payload := map[string]any{
		"metadata": map[string]any{"name": "api"},
		"spec":     map[string]any{"image": "nginx:2", "kind": "web", "port": float64(8080)},
	}
	raw, _ := json.Marshal(payload)
	createReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/native/tenant-a/applications", strings.NewReader(string(raw)))
	createResp, err := http.DefaultClient.Do(createReq)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, createResp.Body)
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d", createResp.StatusCode)
	}
	if got := readEvent(); got != "invalidate" {
		t.Fatalf("next event = %q, want invalidate", got)
	}
}

func TestNativeProfileConditionalApplicationActions(t *testing.T) {
	client := profileFixtureClient(t)
	handler, err := NewNativeHandler(NativeDeps{
		Access: fakeProfileAccess{client: client},
		Scopes: []NativeScope{{Namespace: "tenant-a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	apps := client.Resource(native.ApplicationGVR).Namespace("tenant-a")
	obj, err := apps.Get(t.Context(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if obj.GetResourceVersion() == "" {
		t.Fatal("fixture missing resourceVersion")
	}
	doPost := func(path, body, uid, rv string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if uid != "" {
			req.Header.Set("X-Luncur-UID", uid)
		}
		if rv != "" {
			req.Header.Set("X-Luncur-ResourceVersion", rv)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	// Stale resourceVersion is a conflict.
	rec := doPost("/v1/native/tenant-a/applications/web/scale", `{"replicas":2}`, string(obj.GetUID()), "stale")
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale scale = %d %s", rec.Code, rec.Body.String())
	}
	// Build with an image payload must never mutate the Application image.
	beforeImage, _, _ := unstructured.NestedString(obj.Object, "spec", "image")
	rec = doPost("/v1/native/tenant-a/applications/web/build", `{"image":"evil:1"}`, string(obj.GetUID()), obj.GetResourceVersion())
	if rec.Code == http.StatusAccepted || rec.Code == http.StatusCreated {
		t.Fatalf("build image payload accepted: %d %s", rec.Code, rec.Body.String())
	}
	after, err := apps.Get(t.Context(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	afterImage, _, _ := unstructured.NestedString(after.Object, "spec", "image")
	if afterImage != beforeImage {
		t.Fatalf("build mutated image from %q to %q", beforeImage, afterImage)
	}
	// Valid scale succeeds and preserves the current image.
	rec = doPost("/v1/native/tenant-a/applications/web/scale", `{"replicas":2}`, string(after.GetUID()), after.GetResourceVersion())
	if rec.Code != http.StatusAccepted {
		t.Fatalf("valid scale = %d %s", rec.Code, rec.Body.String())
	}
	scaled, err := apps.Get(t.Context(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	replicas, _, _ := unstructured.NestedInt64(scaled.Object, "spec", "replicas")
	image, _, _ := unstructured.NestedString(scaled.Object, "spec", "image")
	if replicas != 2 || image != beforeImage {
		t.Fatalf("scale result replicas=%d image=%q", replicas, image)
	}
	// A replaced Release rejects promotion using the old UID.
	release := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.ReleaseKind,
		"metadata": map[string]any{"namespace": "tenant-a", "name": "v1", "uid": "release-uid"},
		"spec":     map[string]any{"image": "nginx@sha256:" + strings.Repeat("a", 64)},
	}}
	if _, err := client.Resource(native.ReleaseGVR).Namespace("tenant-a").Create(t.Context(), release, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	rec = doPost("/v1/native/tenant-a/applications/web/promote", `{"release":"v1","uid":"old-uid"}`, string(scaled.GetUID()), scaled.GetResourceVersion())
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale release promote = %d %s", rec.Code, rec.Body.String())
	}
}

func TestNativeProfileReadinessWaitsForInformerPermission(t *testing.T) {
	client := profileFixtureClient(t)
	client.PrependReactor("list", "applications", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(native.ApplicationGVR.GroupResource(), "", errors.New("forbidden"))
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler, err := NewNativeHandler(NativeDeps{
		Kube:    kube.NewForTest(client, nil),
		Access:  fakeProfileAccess{client: client},
		Scopes:  []NativeScope{{Namespace: "tenant-a"}},
		Context: ctx,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/readyz", "/v1/health"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s with forbidden informer = %d %s, want 503", path, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/livez = %d, want 200", rec.Code)
	}
}

package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/gpuquota/repositories"
	"github.com/sutantodadang/luncur/internal/gpuquota/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeQuotaService struct {
	err    error
	gotGPU int64
	gotCPU int64
	gotMem int64
}

func (f *fakeQuotaService) SetGPUQuota(_ context.Context, _ repositories.Project, n int64) error {
	f.gotGPU = n
	return f.err
}
func (f *fakeQuotaService) SetProjectQuota(_ context.Context, _ repositories.Project, cpu, mem int64) error {
	f.gotCPU, f.gotMem = cpu, mem
	return f.err
}
func (f *fakeQuotaService) ValidateGPUBudget(context.Context, repositories.Project, int64) error {
	return nil
}
func (f *fakeQuotaService) ProjectEnvNamespaces(context.Context, repositories.Project) ([]string, error) {
	return nil, nil
}
func (f *fakeQuotaService) SyncGPUQuotaIn(context.Context, string, int64, bool) error { return nil }
func (f *fakeQuotaService) SyncProjectQuotaIn(context.Context, string, int64, int64, bool) error {
	return nil
}

func newQuotaRouterFixture(svc *fakeQuotaService) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	flashes := []string{}
	wrap := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, store.User{ID: 1}) }
	}
	p := repositories.Project{ID: 1, Name: "p"}
	RegisterRoutes(mux, Dependencies{
		Service:   svc,
		AdminOnly: wrap,
		UIPage:    wrap,
		ResolveProject: func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool) {
			return p, true
		},
		UIAdmin: func(http.ResponseWriter, store.User) bool { return true },
		ResolveUIProject: func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool) {
			return p, true
		},
		Flash: func(_ http.ResponseWriter, _, msg string) { flashes = append(flashes, msg) },
	})
	return mux, &flashes
}

func TestQuotaAPIRoutes(t *testing.T) {
	svc := &fakeQuotaService{}
	mux, _ := newQuotaRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/p/gpu-quota", strings.NewReader(`{"quota":2}`)))
	if rec.Code != http.StatusOK || svc.gotGPU != 2 || !strings.Contains(rec.Body.String(), `"gpu_quota":2`) {
		t.Fatalf("gpu status=%d body=%s got=%d", rec.Code, rec.Body.String(), svc.gotGPU)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/p/quota", strings.NewReader(`{"cpu_milli":500,"memory_mb":256}`)))
	if rec.Code != http.StatusOK || svc.gotCPU != 500 || svc.gotMem != 256 {
		t.Fatalf("quota status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = &services.KubeError{Err: errors.New("apply fail")}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/p/gpu-quota", strings.NewReader(`{"quota":1}`)))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "kube_error") {
		t.Fatalf("kube error status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = errors.New("negative")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/p/quota", strings.NewReader(`{"cpu_milli":-1}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad quota status=%d", rec.Code)
	}
}

func TestQuotaUIRoutes(t *testing.T) {
	svc := &fakeQuotaService{}
	mux, flashes := newQuotaRouterFixture(svc)
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	rec := post("/ui/projects/p/gpu-quota", url.Values{"quota": {"2"}}.Encode())
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/projects/p" || len(*flashes) != 1 {
		t.Fatalf("ui gpu status=%d loc=%q flashes=%v", rec.Code, rec.Header().Get("Location"), *flashes)
	}
	rec = post("/ui/projects/p/quota", url.Values{"cpu": {"500"}, "memory": {""}}.Encode())
	if rec.Code != http.StatusSeeOther || svc.gotMem != 0 || len(*flashes) != 2 {
		t.Fatalf("ui quota status=%d loc=%q flashes=%v", rec.Code, rec.Header().Get("Location"), *flashes)
	}
	rec = post("/ui/projects/p/gpu-quota", url.Values{"quota": {"bad"}}.Encode())
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "invalid+gpu+quota") {
		t.Fatalf("ui bad status=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
}

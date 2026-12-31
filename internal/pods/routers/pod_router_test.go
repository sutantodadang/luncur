package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/pods/repositories"
	"github.com/sutantodadang/luncur/internal/pods/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakePodService struct {
	pods []repositories.PodInfo
	err  error
}

func (f *fakePodService) AppPods(context.Context, string, string) ([]repositories.PodInfo, error) {
	return f.pods, f.err
}

func newPodRouterFixture(svc *fakePodService, appOK bool) *http.ServeMux {
	mux := http.NewServeMux()
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed: func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { next(w, r, store.User{ID: 1}) }
		},
		ResolveApp: func(w http.ResponseWriter, _ *http.Request, _ store.User) (string, string, bool) {
			if !appOK {
				http.Error(w, "not found", http.StatusNotFound)
				return "", "", false
			}
			return "luncur-shop", "web", true
		},
	})
	return mux
}

func TestPodRouteSuccessAndFailure(t *testing.T) {
	svc := &fakePodService{pods: []repositories.PodInfo{{Name: "web-1", Phase: "Running", Ready: true}}}
	mux := newPodRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/shop/apps/web/pods", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"web-1"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrKubeUnavailable
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/shop/apps/web/pods", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "kubernetes_unavailable") {
		t.Fatalf("no kube status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = errors.New("kube down")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/shop/apps/web/pods", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "kube_error") {
		t.Fatalf("kube failure status=%d body=%s", rec.Code, rec.Body.String())
	}
	mux = newPodRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/shop/apps/web/pods", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing app status=%d", rec.Code)
	}
}

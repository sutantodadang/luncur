package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/health/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeHealthService struct {
	err error
	got string
}

func (f *fakeHealthService) SetHealth(_ context.Context, _ services.App, path string, sync func(context.Context, services.App) error) error {
	f.got = path
	if f.err != nil {
		return f.err
	}
	if sync != nil {
		return sync(context.Background(), services.App{ID: 1, HealthPath: path})
	}
	return nil
}

func newHealthRouterFixture(svc *fakeHealthService) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	flash := []string{}
	user := store.User{ID: 1}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  authed,
		UIPage:  authed,
		ResolveAPI: func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool) {
			return Resolved{App: services.App{ID: 1, Kind: "web"}, Sync: func(context.Context, services.App) error { return nil }}, true
		},
		ResolveUI: func(http.ResponseWriter, *http.Request, store.User) (UIResolved, bool) {
			return UIResolved{
				App:      services.App{ID: 1, Kind: "web"},
				Sync:     func(context.Context, services.App) error { return nil },
				Redirect: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusSeeOther) },
			}, true
		},
		Flash: func(_ http.ResponseWriter, _, msg string) { flash = append(flash, msg) },
	})
	return mux, &flash
}

func TestHealthAPIRoute(t *testing.T) {
	svc := &fakeHealthService{}
	mux, _ := newHealthRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/health", strings.NewReader(`{"path":"/healthz"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"health_path":"/healthz"`) || svc.got != "/healthz" {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/health", strings.NewReader(`{`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json status=%d", rec.Code)
	}
	svc.err = services.ErrAppEjected
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/health", strings.NewReader(`{"path":"/x"}`)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "app_ejected") {
		t.Fatalf("ejected status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrKindMismatch
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/health", strings.NewReader(`{"path":"/x"}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "kind_mismatch") {
		t.Fatalf("kind status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = errors.New("bad path")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/health", strings.NewReader(`{"path":"bad"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("validation status=%d", rec.Code)
	}
}

func TestHealthUIRoute(t *testing.T) {
	svc := &fakeHealthService{}
	mux, flash := newHealthRouterFixture(svc)
	form := url.Values{"health_path": {"/healthz"}}
	req := httptest.NewRequest(http.MethodPost, "/ui/projects/p/apps/a/health", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(*flash) == 0 {
		t.Fatalf("ui status=%d flash=%v", rec.Code, *flash)
	}
	svc.err = services.ErrAppEjected
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("ui ejected status=%d", rec.Code)
	}
}

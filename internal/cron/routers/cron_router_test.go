package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/cron/repositories"
	"github.com/sutantodadang/luncur/internal/cron/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeCronService struct {
	triggered bool
	err       error
}

func (f *fakeCronService) SetSuspended(context.Context, repositories.App, bool) error { return f.err }
func (f *fakeCronService) Trigger(context.Context, repositories.App) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return "job-1", nil
}
func (f *fakeCronService) Runs(context.Context, repositories.App) ([]repositories.Run, error) {
	return []repositories.Run{{Name: "r1"}}, f.err
}

func newCronRouterFixture(svc *fakeCronService, kind string) *http.ServeMux {
	mux := http.NewServeMux()
	user := store.User{ID: 1}
	app := repositories.App{ID: 1, Name: "nightly", Kind: kind, Namespace: "ns"}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  authed,
		UIPage:  authed,
		ResolveWrite: func(http.ResponseWriter, *http.Request, store.User) (repositories.App, bool) {
			return app, true
		},
		ResolveRead: func(http.ResponseWriter, *http.Request, store.User) (repositories.App, bool) {
			return app, true
		},
		ResolveUI: func(http.ResponseWriter, *http.Request, store.User) (UIResolved, bool) {
			return UIResolved{App: app, Redirect: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusSeeOther) }}, true
		},
		Flash: func(http.ResponseWriter, string, string) {},
	})
	return mux
}

func TestCronAPIRoutes(t *testing.T) {
	svc := &fakeCronService{}
	mux := newCronRouterFixture(svc, "cron")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/pause", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"suspended":true`) {
		t.Fatalf("pause status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/trigger", nil))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"job":"job-1"`) {
		t.Fatalf("trigger status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/apps/a/cron-runs", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"r1"`) {
		t.Fatalf("runs status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrNotDeployed
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/trigger", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_deployed") {
		t.Fatalf("trigger conflict status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = nil
	mux = newCronRouterFixture(svc, "web")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/pause", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "kind_mismatch") {
		t.Fatalf("non-cron status=%d body=%s", rec.Code, rec.Body.String())
	}
}

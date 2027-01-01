package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/uptime/repositories"
	"github.com/sutantodadang/luncur/internal/uptime/services"
)

type fakeUptimeService struct {
	view  services.View
	in    repositories.Incident
	err   error
	gotID int64
}

func (f *fakeUptimeService) Round(context.Context)                   {}
func (f *fakeUptimeService) Rollup(context.Context, time.Time) error { return nil }
func (f *fakeUptimeService) View(context.Context, repositories.Project, repositories.Environment, repositories.App, int) (services.View, error) {
	return f.view, f.err
}
func (f *fakeUptimeService) Set(context.Context, repositories.App, *bool, *bool, *string) error {
	return f.err
}
func (f *fakeUptimeService) ListIncidents(context.Context, int64, int) ([]repositories.Incident, error) {
	return []repositories.Incident{f.in}, f.err
}
func (f *fakeUptimeService) OpenIncident(context.Context, repositories.Project, string, string, string) (repositories.Incident, error) {
	return f.in, f.err
}
func (f *fakeUptimeService) GetProjectIncident(_ context.Context, _ int64, id int64) (repositories.Incident, error) {
	f.gotID = id
	return f.in, f.err
}
func (f *fakeUptimeService) AddIncidentUpdate(context.Context, int64, string) error { return f.err }
func (f *fakeUptimeService) ResolveIncident(context.Context, int64) error           { return f.err }
func (f *fakeUptimeService) GetIncident(context.Context, int64) (repositories.Incident, error) {
	return f.in, f.err
}

func newUptimeRouterFixture(svc *fakeUptimeService) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	flashes := []string{}
	user := store.User{ID: 1}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	p := repositories.Project{ID: 1, Name: "p", DefaultEnv: "prod"}
	a := repositories.App{ID: 2, Name: "a"}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  authed,
		UIPage:  authed,
		ResolveEnvRead: func(http.ResponseWriter, *http.Request, store.User) (ResolvedApp, bool) {
			return ResolvedApp{Project: p, App: a}, true
		},
		ResolveEnvWrite: func(http.ResponseWriter, *http.Request, store.User) (ResolvedApp, bool) {
			return ResolvedApp{Project: p, App: a}, true
		},
		ResolveProjectRead:  func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool) { return p, true },
		ResolveProjectWrite: func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool) { return p, true },
		ResolveUIApp: func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, repositories.App, bool) {
			return p, a, true
		},
		ResolveUIProject: func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool) { return p, true },
		Flash:            func(_ http.ResponseWriter, _, msg string) { flashes = append(flashes, msg) },
		RedirectAppUI: func(w http.ResponseWriter, _ *http.Request, _ repositories.Project, _ repositories.App) {
			w.WriteHeader(http.StatusSeeOther)
		},
		RedirectProjectUI: func(w http.ResponseWriter, _ *http.Request, _ repositories.Project) {
			w.WriteHeader(http.StatusSeeOther)
		},
	})
	return mux, &flashes
}

func TestUptimeAndIncidentAPIRoutes(t *testing.T) {
	svc := &fakeUptimeService{view: services.View{URL: "http://probe", Enabled: true}, in: repositories.Incident{ID: 7, Title: "down"}}
	mux, _ := newUptimeRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/apps/a/uptime", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"url":"http://probe"`) {
		t.Fatalf("get status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/p/apps/a/uptime", strings.NewReader(`{"enabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("put status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/incidents", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"title":"down"`) {
		t.Fatalf("list incidents status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/incidents", strings.NewReader(`{"title":"x"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("open incident status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/incidents/7/updates", strings.NewReader(`{"body":"note"}`)))
	if rec.Code != http.StatusOK || svc.gotID != 7 {
		t.Fatalf("update status=%d body=%s id=%d", rec.Code, rec.Body.String(), svc.gotID)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/incidents/bad/updates", strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id status=%d", rec.Code)
	}
}

func TestUptimeAndIncidentUIRoutes(t *testing.T) {
	svc := &fakeUptimeService{}
	mux, flashes := newUptimeRouterFixture(svc)
	form := url.Values{"enabled": {"on"}, "path": {"/healthz"}}
	req := httptest.NewRequest(http.MethodPost, "/ui/projects/p/apps/a/uptime", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(*flashes) != 1 {
		t.Fatalf("ui uptime status=%d flashes=%v", rec.Code, *flashes)
	}
	req = httptest.NewRequest(http.MethodPost, "/ui/projects/p/incidents", strings.NewReader(url.Values{"action": {"open"}, "title": {"t"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(*flashes) != 2 {
		t.Fatalf("ui incident status=%d flashes=%v", rec.Code, *flashes)
	}
}

package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/statuspages/repositories"
	"github.com/sutantodadang/luncur/internal/statuspages/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeStatusService struct {
	view        services.PublicStatus
	viewErr     error
	page        repositories.StatusPage
	pageErr     error
	setErr      error
	deleteErr   error
	lastProject repositories.Project
}

func (f *fakeStatusService) PublicView(context.Context, string) (services.PublicStatus, error) {
	return f.view, f.viewErr
}
func (f *fakeStatusService) Get(context.Context, int64) (repositories.StatusPage, error) {
	return f.page, f.pageErr
}
func (f *fakeStatusService) Set(_ context.Context, p repositories.Project, slug, title string, apps []string, enabled bool) (repositories.StatusPage, error) {
	f.lastProject = p
	if f.setErr != nil {
		return repositories.StatusPage{}, f.setErr
	}
	return repositories.StatusPage{ProjectID: p.ID, Slug: slug, Title: title, Apps: apps, Enabled: enabled}, nil
}
func (f *fakeStatusService) Delete(context.Context, int64) error { return f.deleteErr }
func (f *fakeStatusService) Invalidate()                         {}

func newStatusRouterFixture(svc *fakeStatusService, write bool) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	rendered := []string{}
	user := store.User{ID: 1}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	project := repositories.Project{ID: 1, Name: "shop", DefaultEnv: "prod"}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  authed,
		ResolveProject: func(w http.ResponseWriter, _ *http.Request, _ store.User) (repositories.Project, bool) {
			return project, true
		},
		ResolveProjectWrite: func(w http.ResponseWriter, _ *http.Request, _ store.User) (repositories.Project, bool) {
			if !write {
				http.Error(w, "forbidden", http.StatusForbidden)
				return repositories.Project{}, false
			}
			return project, true
		},
		StatusLimited: func(next http.HandlerFunc) http.HandlerFunc { return next },
		RenderPublic: func(_ http.ResponseWriter, _ *http.Request, v services.PublicStatus, slug string) {
			rendered = append(rendered, slug+"|"+v.Overall)
		},
	})
	return mux, &rendered
}

func TestStatusPagePublicRoutes(t *testing.T) {
	svc := &fakeStatusService{view: services.PublicStatus{Title: "Acme", Overall: "degraded"}}
	mux, rendered := newStatusRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status/acme.json", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"overall":"degraded"`) || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("json status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status/acme/badge.svg", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "degraded") || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("badge status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status/acme", nil))
	if rec.Code != http.StatusOK || len(*rendered) != 1 || (*rendered)[0] != "acme|degraded" {
		t.Fatalf("html status=%d rendered=%v", rec.Code, *rendered)
	}
	svc.viewErr = errors.New("missing")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown slug status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status/nope.json", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown json status=%d", rec.Code)
	}
}

func TestStatusPageManagementRoutes(t *testing.T) {
	svc := &fakeStatusService{pageErr: services.ErrNotFound}
	mux, _ := newStatusRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/shop/status-page", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("get missing status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/shop/status-page", strings.NewReader(`{"slug":"acme","title":"Acme","apps":["web"]}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"path":"/status/acme"`) || svc.lastProject.ID != 1 {
		t.Fatalf("put status=%d body=%s project=%+v", rec.Code, rec.Body.String(), svc.lastProject)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/shop/status-page", strings.NewReader(`{"slug":"acme"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("second put status=%d", rec.Code)
	}
	svc.setErr = services.ErrSlugTaken
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/shop/status-page", strings.NewReader(`{"slug":"dup"}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("taken slug status=%d", rec.Code)
	}
	svc.setErr = nil
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/projects/shop/status-page", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	mux, _ = newStatusRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/shop/status-page", strings.NewReader(`{}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-writer status=%d", rec.Code)
	}
}

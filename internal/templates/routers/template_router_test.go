package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/templates"
	"github.com/sutantodadang/luncur/internal/templates/repositories"
	"github.com/sutantodadang/luncur/internal/templates/services"
)

type fakeTemplateService struct {
	results []templates.Template
	res     services.Result
	err     error
	got     string
}

func (f *fakeTemplateService) List() []templates.Template { return f.results }
func (f *fakeTemplateService) Install(_ context.Context, _ repositories.Project, _ repositories.Environment, _ repositories.User, tpl templates.Template, appName string, _ map[string]string) (services.Result, error) {
	f.got = appName
	if f.err != nil {
		return f.res, f.err
	}
	out := f.res
	if out.App == "" {
		out.App = tpl.Name
	}
	return out, nil
}

func newTemplateRouterFixture(svc *fakeTemplateService) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	flashes := []string{}
	user := store.User{ID: 1}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	resolved := Resolved{
		Project:     repositories.Project{ID: 1, Name: "shop", DefaultEnv: "prod"},
		Environment: repositories.Environment{ID: 2, Name: "prod", Namespace: "ns"},
	}
	RegisterRoutes(mux, Dependencies{
		Service:    svc,
		Authed:     authed,
		UIPage:     authed,
		ResolveAPI: func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool) { return resolved, true },
		ResolveUI:  func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool) { return resolved, true },
		CheckKube:  func(http.ResponseWriter) bool { return true },
		CheckKubeUI: func(http.ResponseWriter) bool {
			return true
		},
		Flash: func(_ http.ResponseWriter, _, msg string) { flashes = append(flashes, msg) },
	})
	return mux, &flashes
}

func TestTemplateAPIRoutes(t *testing.T) {
	svc := &fakeTemplateService{results: []templates.Template{{Name: "n8n", Title: "n8n", App: templates.App{Image: "n8nio/n8n:1"}}}, res: services.Result{App: "flows", Seq: 1}}
	mux, _ := newTemplateRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/templates", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"n8n"`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/shop/templates/n8n/install", strings.NewReader(`{"app_name":"flows"}`)))
	if rec.Code != http.StatusAccepted || svc.got != "flows" || !strings.Contains(rec.Body.String(), `"seq":1`) {
		t.Fatalf("install status=%d body=%s got=%q", rec.Code, rec.Body.String(), svc.got)
	}
	svc.err = services.ErrAppExists
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/shop/templates/n8n/install", strings.NewReader(`{}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = nil
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/shop/templates/n8n/install", strings.NewReader(`{`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/shop/templates/nope/install", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown status=%d", rec.Code)
	}
}

func TestTemplateUIRoute(t *testing.T) {
	svc := &fakeTemplateService{res: services.Result{App: "flows", Seq: 2}}
	mux, flashes := newTemplateRouterFixture(svc)
	form := url.Values{"app_name": {"flows"}}
	req := httptest.NewRequest(http.MethodPost, "/ui/projects/shop/templates/n8n", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/projects/shop/apps/flows" || len(*flashes) != 1 {
		t.Fatalf("ui status=%d loc=%q flashes=%v", rec.Code, rec.Header().Get("Location"), *flashes)
	}
	svc.res.Error = "addon: boom"
	svc.err = context.Canceled
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/projects/shop" || len(*flashes) != 2 {
		t.Fatalf("ui failure status=%d loc=%q flashes=%v", rec.Code, rec.Header().Get("Location"), *flashes)
	}
}

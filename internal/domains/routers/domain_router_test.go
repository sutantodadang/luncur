package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/domains/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeDomainService struct {
	services.Service
	addOut     store.Domain
	addWarning string
	addErr     error
	list       []store.Domain
	listErr    error
	deleteErr  error
	deleteHost string
	retryErr   error
	retryHost  string
	provider   string
}

func (f *fakeDomainService) AddDomain(context.Context, store.Project, store.Environment, store.App, string) (store.Domain, string, error) {
	return f.addOut, f.addWarning, f.addErr
}
func (f *fakeDomainService) ListDomains(context.Context, store.App) ([]store.Domain, error) {
	return f.list, f.listErr
}
func (f *fakeDomainService) DeleteDomain(_ context.Context, _ store.Project, _ store.Environment, _ store.App, hostname string) error {
	f.deleteHost = hostname
	return f.deleteErr
}
func (f *fakeDomainService) RetryDomain(_ context.Context, _ store.Project, _ store.Environment, _ store.App, hostname string) error {
	f.retryHost = hostname
	return f.retryErr
}
func (f *fakeDomainService) CertProviderName() string {
	if f.provider == "" {
		return "builtin"
	}
	return f.provider
}

type routerFixture struct {
	mux     *http.ServeMux
	flashes []string
}

func newRouterFixture(svc *fakeDomainService, app store.App) *routerFixture {
	f := &routerFixture{mux: http.NewServeMux()}
	p, env := store.Project{ID: 1, Name: "p"}, store.Environment{ID: 2, Name: "develop"}
	wrap := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, store.User{ID: 1}) }
	}
	RegisterRoutes(f.mux, Dependencies{
		Service: svc,
		Authed:  wrap,
		UIPage:  wrap,
		ResolveEnvRead: func(http.ResponseWriter, *http.Request, store.User) (store.Project, store.Environment, bool) {
			return p, env, true
		},
		ResolveEnvWrite: func(http.ResponseWriter, *http.Request, store.User) (store.Project, store.Environment, bool) {
			return p, env, true
		},
		ResolveApp: func(http.ResponseWriter, store.Project, store.Environment, string) (store.App, bool) {
			return app, true
		},
		RefuseEjected: func(w http.ResponseWriter, a store.App) bool {
			if a.Ejected {
				writeError(w, http.StatusConflict, "app_ejected", services.ErrAppEjected.Error())
				return true
			}
			return false
		},
		ResolveUIProjectWrite: func(http.ResponseWriter, *http.Request, store.User) (store.Project, bool) {
			return p, true
		},
		ResolveUIApp: func(http.ResponseWriter, *http.Request, store.Project) (store.App, bool) {
			return app, true
		},
		ResolveUIAppEnv: func(http.ResponseWriter, store.App) (store.Environment, bool) {
			return env, true
		},
		Flash: func(_ http.ResponseWriter, _, msg string) { f.flashes = append(f.flashes, msg) },
		RedirectApp: func(w http.ResponseWriter, r *http.Request, p store.Project, a store.App) {
			http.Redirect(w, r, "/ui/projects/"+p.Name+"/apps/"+a.Name+"?tab=wire", http.StatusSeeOther)
		},
	})
	return f
}

func (f *routerFixture) do(method, path, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func TestDomainAPIRoutes(t *testing.T) {
	app := store.App{ID: 3, Name: "web", Kind: "web"}
	svc := &fakeDomainService{
		addOut: store.Domain{Hostname: "www.example.com", CertificateState: store.CertificateState{CertStatus: "none"}},
		list:   []store.Domain{{Hostname: "www.example.com", CertificateState: store.CertificateState{CertStatus: "none"}}},
	}
	f := newRouterFixture(svc, app)

	rec := f.do(http.MethodPost, "/v1/projects/p/apps/web/domains", "application/json", `{"hostname":"www.example.com"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"hostname":"www.example.com"`) {
		t.Fatalf("add status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.addWarning = "dns warn"
	rec = f.do(http.MethodPost, "/v1/projects/p/apps/web/domains", "application/json", `{"hostname":"www.example.com"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"dns_warning":"dns warn"`) {
		t.Fatalf("add warning status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = f.do(http.MethodPost, "/v1/projects/p/apps/web/domains", "application/json", `{`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid JSON body") {
		t.Fatalf("bad json status=%d body=%s", rec.Code, rec.Body.String())
	}

	svc.addErr = services.ErrAppEjected
	rec = f.do(http.MethodPost, "/v1/projects/p/apps/web/domains", "application/json", `{"hostname":"a.example.com"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"app_ejected"`) {
		t.Fatalf("ejected status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.addErr = &services.KindMismatchError{Err: errors.New("domains are only supported for web apps")}
	rec = f.do(http.MethodPost, "/v1/projects/p/apps/web/domains", "application/json", `{"hostname":"a.example.com"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"kind_mismatch"`) || !strings.Contains(rec.Body.String(), "only supported for web apps") {
		t.Fatalf("kind mismatch status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.addErr = errors.New("duplicate")
	rec = f.do(http.MethodPost, "/v1/projects/p/apps/web/domains", "application/json", `{"hostname":"a.example.com"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"bad_request"`) || !strings.Contains(rec.Body.String(), "duplicate") {
		t.Fatalf("bad add status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = f.do(http.MethodGet, "/v1/projects/p/apps/web/domains", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hostname":"www.example.com"`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = f.do(http.MethodGet, "/v1/projects/p/envs/develop/apps/web/domains", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("env twin list status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.listErr = errors.New("db down")
	rec = f.do(http.MethodGet, "/v1/projects/p/apps/web/domains", "", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"internal"`) {
		t.Fatalf("list err status=%d body=%s", rec.Code, rec.Body.String())
	}

	svc.deleteErr = store.ErrNotFound
	rec = f.do(http.MethodDelete, "/v1/projects/p/apps/web/domains/nope.example.com", "", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such domain") {
		t.Fatalf("delete missing status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.deleteErr = nil
	rec = f.do(http.MethodDelete, "/v1/projects/p/apps/web/domains/www.example.com", "", "")
	if rec.Code != http.StatusNoContent || svc.deleteHost != "www.example.com" {
		t.Fatalf("delete status=%d host=%q", rec.Code, svc.deleteHost)
	}
	svc.deleteErr = errors.New("boom")
	rec = f.do(http.MethodDelete, "/v1/projects/p/apps/web/domains/www.example.com", "", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("delete err status=%d", rec.Code)
	}

	svc.retryErr = store.ErrNotFound
	rec = f.do(http.MethodPost, "/v1/projects/p/apps/web/domains/nope/retry", "application/json", "{}")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such domain") {
		t.Fatalf("retry missing status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.retryErr = nil
	rec = f.do(http.MethodPost, "/v1/projects/p/apps/web/domains/www.example.com/retry", "application/json", "{}")
	if rec.Code != http.StatusAccepted || svc.retryHost != "www.example.com" {
		t.Fatalf("retry status=%d host=%q", rec.Code, svc.retryHost)
	}
	svc.provider = "traefik"
	rec = f.do(http.MethodPost, "/v1/projects/p/apps/web/domains/www.example.com/retry", "application/json", "{}")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"wrong_provider"`) {
		t.Fatalf("retry provider status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestDomainAPIEjectedDelete(t *testing.T) {
	svc := &fakeDomainService{}
	f := newRouterFixture(svc, store.App{ID: 3, Name: "web", Kind: "web", Ejected: true})
	rec := f.do(http.MethodDelete, "/v1/projects/p/apps/web/domains/www.example.com", "", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"app_ejected"`) || svc.deleteHost != "" {
		t.Fatalf("ejected delete status=%d body=%s host=%q", rec.Code, rec.Body.String(), svc.deleteHost)
	}
}

func TestDomainUIRoutes(t *testing.T) {
	app := store.App{ID: 3, Name: "web", Kind: "web"}
	svc := &fakeDomainService{}
	f := newRouterFixture(svc, app)

	rec := f.do(http.MethodPost, "/ui/projects/p/apps/web/domains", "application/x-www-form-urlencoded", "hostname=www.example.com")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/projects/p/apps/web?tab=wire" || len(f.flashes) != 1 || f.flashes[0] != "domain added" {
		t.Fatalf("ui add status=%d loc=%q flashes=%v", rec.Code, rec.Header().Get("Location"), f.flashes)
	}
	svc.addWarning = "dns warn"
	f.flashes = nil
	rec = f.do(http.MethodPost, "/ui/projects/p/apps/web/domains", "application/x-www-form-urlencoded", "hostname=www.example.com")
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/ui/projects/p/apps/web?warn=") || !strings.HasSuffix(loc, "&tab=wire") || len(f.flashes) != 1 {
		t.Fatalf("ui add warning status=%d loc=%q flashes=%v", rec.Code, loc, f.flashes)
	}
	svc.addErr = services.ErrAppEjected
	rec = f.do(http.MethodPost, "/ui/projects/p/apps/web/domains", "application/x-www-form-urlencoded", "hostname=www.example.com")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), services.ErrAppEjected.Error()) {
		t.Fatalf("ui add ejected status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.addErr = errors.New("bad hostname")
	rec = f.do(http.MethodPost, "/ui/projects/p/apps/web/domains", "application/x-www-form-urlencoded", "hostname=bad")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "bad hostname") {
		t.Fatalf("ui add bad status=%d body=%s", rec.Code, rec.Body.String())
	}

	svc.deleteErr = store.ErrNotFound
	rec = f.do(http.MethodPost, "/ui/projects/p/apps/web/domains/delete", "application/x-www-form-urlencoded", "hostname=nope")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such domain") {
		t.Fatalf("ui delete missing status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.deleteErr = nil
	f.flashes = nil
	rec = f.do(http.MethodPost, "/ui/projects/p/apps/web/domains/delete", "application/x-www-form-urlencoded", "hostname=www.example.com")
	if rec.Code != http.StatusSeeOther || svc.deleteHost != "www.example.com" || len(f.flashes) != 1 || f.flashes[0] != "domain removed" {
		t.Fatalf("ui delete status=%d host=%q flashes=%v", rec.Code, svc.deleteHost, f.flashes)
	}

	svc.retryErr = store.ErrNotFound
	rec = f.do(http.MethodPost, "/ui/projects/p/apps/web/domains/retry", "application/x-www-form-urlencoded", "hostname=nope")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such domain") {
		t.Fatalf("ui retry missing status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.retryErr = nil
	f.flashes = nil
	rec = f.do(http.MethodPost, "/ui/projects/p/apps/web/domains/retry", "application/x-www-form-urlencoded", "hostname=www.example.com")
	if rec.Code != http.StatusSeeOther || svc.retryHost != "www.example.com" || len(f.flashes) != 1 || f.flashes[0] != "domain retry started" {
		t.Fatalf("ui retry status=%d host=%q flashes=%v", rec.Code, svc.retryHost, f.flashes)
	}
	svc.provider = "traefik"
	rec = f.do(http.MethodPost, "/ui/projects/p/apps/web/domains/retry", "application/x-www-form-urlencoded", "hostname=www.example.com")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "cert retry only applies to the builtin provider") {
		t.Fatalf("ui retry provider status=%d body=%s", rec.Code, rec.Body.String())
	}

	ejected := newRouterFixture(&fakeDomainService{}, store.App{ID: 3, Name: "web", Kind: "web", Ejected: true})
	rec = ejected.do(http.MethodPost, "/ui/projects/p/apps/web/domains/delete", "application/x-www-form-urlencoded", "hostname=www.example.com")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), services.ErrAppEjected.Error()) {
		t.Fatalf("ui delete ejected status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = ejected.do(http.MethodPost, "/ui/projects/p/apps/web/domains/retry", "application/x-www-form-urlencoded", "hostname=www.example.com")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), services.ErrAppEjected.Error()) {
		t.Fatalf("ui retry ejected status=%d body=%s", rec.Code, rec.Body.String())
	}
}

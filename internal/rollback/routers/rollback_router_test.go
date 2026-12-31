package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/rollback/repositories"
	"github.com/sutantodadang/luncur/internal/rollback/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeRollbackService struct {
	dep repositories.Deployment
	err error
	got string
}

func (f *fakeRollbackService) Rollback(_ context.Context, _ repositories.Project, _ repositories.Environment, _ repositories.App, _ int64, deployID string) (repositories.Deployment, error) {
	f.got = deployID
	if f.err != nil {
		return repositories.Deployment{}, f.err
	}
	return f.dep, nil
}

func newRollbackRouterFixture(svc *fakeRollbackService) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	flashes := []string{}
	user := store.User{ID: 1}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	app := repositories.App{ID: 1, Name: "a"}
	env := repositories.Environment{ID: 2, Name: "prod"}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  authed,
		UIPage:  authed,
		ResolveAPI: func(http.ResponseWriter, *http.Request, store.User) (ResolvedAPI, bool) {
			return ResolvedAPI{Project: repositories.Project{ID: 1, Name: "p"}, Environment: env, App: app}, true
		},
		ResolveUI: func(http.ResponseWriter, *http.Request, store.User) (ResolvedUI, bool) {
			return ResolvedUI{Project: repositories.Project{ID: 1, Name: "p"}, App: app}, true
		},
		ResolveUIEnv: func(http.ResponseWriter, repositories.Project, repositories.App) (repositories.Environment, bool) {
			return env, true
		},
		CheckKube:     func(http.ResponseWriter) bool { return true },
		CheckKubeUI:   func(http.ResponseWriter) bool { return true },
		ValidDeployID: func(s string) bool { return s != "bad" },
		Flash: func(_ http.ResponseWriter, _, msg string) {
			flashes = append(flashes, msg)
		},
		RedirectUI: func(w http.ResponseWriter, _ *http.Request, _ repositories.Project, _ repositories.App) {
			w.WriteHeader(http.StatusSeeOther)
		},
	})
	return mux, &flashes
}

func TestRollbackAPIRoutes(t *testing.T) {
	svc := &fakeRollbackService{dep: repositories.Deployment{ID: "rb1", Seq: 3, Status: "live"}}
	mux, _ := newRollbackRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/rollback", strings.NewReader(`{}`)))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"deployment_id":"rb1"`) || !strings.Contains(rec.Body.String(), `"status":"live"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/rollback", strings.NewReader(`{"deploy_id":"bad"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id status=%d", rec.Code)
	}
	svc.err = &services.ImageMissingError{Ref: "img:1"}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/rollback", strings.NewReader(`{}`)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "image_missing") {
		t.Fatalf("missing status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrNoRollbackTarget
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/rollback", strings.NewReader(`{}`)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no_target") {
		t.Fatalf("no target status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = &services.RegistryCheckError{Err: context.DeadlineExceeded}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/rollback", strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "registry_error") {
		t.Fatalf("registry status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRollbackUIRoute(t *testing.T) {
	svc := &fakeRollbackService{}
	mux, flashes := newRollbackRouterFixture(svc)
	form := url.Values{"deploy_id": {"d1"}}
	req := httptest.NewRequest(http.MethodPost, "/ui/projects/p/apps/a/rollback", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || svc.got != "d1" || len(*flashes) != 1 {
		t.Fatalf("ui status=%d got=%q flashes=%v", rec.Code, svc.got, *flashes)
	}
	req = httptest.NewRequest(http.MethodPost, "/ui/projects/p/apps/a/rollback", strings.NewReader(url.Values{"deploy_id": {"bad"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ui bad id status=%d", rec.Code)
	}
}

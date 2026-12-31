package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/redeploy/repositories"
	"github.com/sutantodadang/luncur/internal/redeploy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeRedeployService struct {
	dep repositories.Deployment
	err error

	calls int
	gotP  repositories.Project
	gotE  repositories.Environment
	gotA  repositories.App
	gotBy int64
}

func (f *fakeRedeployService) Redeploy(_ context.Context, p repositories.Project, env repositories.Environment, a repositories.App, userID int64) (repositories.Deployment, error) {
	f.calls++
	f.gotP = p
	f.gotE = env
	f.gotA = a
	f.gotBy = userID
	if f.err != nil {
		return repositories.Deployment{}, f.err
	}
	return f.dep, nil
}

type fixtureState struct {
	flashes   []string
	redirects int
	envCalls  int
}

func newRedeployRouterFixture(svc *fakeRedeployService, api ResolvedAPI, ui ResolvedUI, opts func(*Dependencies)) (*http.ServeMux, *fixtureState) {
	mux := http.NewServeMux()
	state := &fixtureState{}
	user := store.User{ID: 7}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	env := repositories.Environment{ID: 2, Name: "production"}
	deps := Dependencies{
		Service: svc,
		Authed:  authed,
		UIPage:  authed,
		ResolveAPI: func(http.ResponseWriter, *http.Request, store.User) (ResolvedAPI, bool) {
			return api, true
		},
		ResolveUI: func(http.ResponseWriter, *http.Request, store.User) (ResolvedUI, bool) {
			return ui, true
		},
		ResolveUIEnv: func(http.ResponseWriter, repositories.Project, repositories.App) (repositories.Environment, bool) {
			state.envCalls++
			return env, true
		},
		CheckKube:   func(http.ResponseWriter) bool { return true },
		CheckKubeUI: func(http.ResponseWriter) bool { return true },
		StatusWord: func(d repositories.Deployment) string {
			return d.Status
		},
		AppURL: func(repositories.App, repositories.Environment, repositories.Project) string {
			return "https://api.example.test"
		},
		Flash: func(_ http.ResponseWriter, _, msg string) {
			state.flashes = append(state.flashes, msg)
		},
		RedirectUI: func(w http.ResponseWriter, _ *http.Request, _ repositories.Project, _ repositories.App) {
			state.redirects++
			w.WriteHeader(http.StatusSeeOther)
		},
	}
	if opts != nil {
		opts(&deps)
	}
	RegisterRoutes(mux, deps)
	return mux, state
}

func defaultAPIResolved() ResolvedAPI {
	return ResolvedAPI{
		Project:     repositories.Project{ID: 1, Name: "web", DefaultEnv: "production"},
		Environment: repositories.Environment{ID: 2, Name: "production"},
		App:         repositories.App{ID: 10, Name: "api", EnvironmentID: 2},
	}
}

func defaultUIResolved() ResolvedUI {
	return ResolvedUI{
		Project: repositories.Project{ID: 1, Name: "web", DefaultEnv: "production"},
		App:     repositories.App{ID: 10, Name: "api", EnvironmentID: 2},
	}
}

func TestRedeployAPIRoutes(t *testing.T) {
	for _, path := range []string{
		"/v1/projects/web/apps/api/redeploy",
		"/v1/projects/web/envs/production/apps/api/redeploy",
	} {
		svc := &fakeRedeployService{dep: repositories.Deployment{ID: "d2", Seq: 2, Status: "deploying"}}
		api := defaultAPIResolved()
		mux, _ := newRedeployRouterFixture(svc, api, defaultUIResolved(), func(d *Dependencies) {
			d.StatusWord = func(repositories.Deployment) string { return "live" }
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		if rec.Code != http.StatusOK ||
			!strings.Contains(rec.Body.String(), `"deployment_id":"d2"`) ||
			!strings.Contains(rec.Body.String(), `"seq":2`) ||
			!strings.Contains(rec.Body.String(), `"status":"live"`) ||
			!strings.Contains(rec.Body.String(), `"url":"https://api.example.test"`) {
			t.Fatalf("%s: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		if svc.calls != 1 || svc.gotP.ID != 1 || svc.gotE.ID != 2 || svc.gotA.ID != 10 || svc.gotBy != 7 {
			t.Fatalf("%s: calls=%d p=%+v env=%+v app=%+v by=%d", path, svc.calls, svc.gotP, svc.gotE, svc.gotA, svc.gotBy)
		}
	}
}

func TestRedeployAPIGitAppAnswers202(t *testing.T) {
	svc := &fakeRedeployService{dep: repositories.Deployment{ID: "d3", Seq: 3, Status: "building"}}
	api := defaultAPIResolved()
	api.App.SourceType = "git"
	mux, _ := newRedeployRouterFixture(svc, api, defaultUIResolved(), nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/web/apps/api/redeploy", nil))
	if rec.Code != http.StatusAccepted ||
		!strings.Contains(rec.Body.String(), `"deployment_id":"d3"`) ||
		!strings.Contains(rec.Body.String(), `"seq":3`) ||
		!strings.Contains(rec.Body.String(), `"status":"building"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRedeployAPIErrorMappings(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
		msg    string
	}{
		{services.ErrAppEjected, http.StatusConflict, "app_ejected", "app is ejected from luncur management"},
		{services.ErrNoDeployYet, http.StatusConflict, "no_deploy", "app has not been deployed yet"},
		{services.ErrKubeUnavailable, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured"},
		{services.ErrBuildUnavailable, http.StatusServiceUnavailable, "build_unavailable", "server has no data directory configured"},
		{errors.New("boom"), http.StatusInternalServerError, "internal", "internal error"},
	}
	for _, tc := range cases {
		svc := &fakeRedeployService{err: tc.err}
		mux, _ := newRedeployRouterFixture(svc, defaultAPIResolved(), defaultUIResolved(), nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/web/apps/api/redeploy", nil))
		body := rec.Body.String()
		if rec.Code != tc.status || !strings.Contains(body, `"code":"`+tc.code+`"`) || !strings.Contains(body, tc.msg) {
			t.Fatalf("err=%v: status=%d body=%s", tc.err, rec.Code, body)
		}
	}
}

func TestRedeployAPIGuardsStopBeforeService(t *testing.T) {
	svc := &fakeRedeployService{dep: repositories.Deployment{ID: "d1"}}
	mux, _ := newRedeployRouterFixture(svc, defaultAPIResolved(), defaultUIResolved(), func(d *Dependencies) {
		d.ResolveAPI = func(w http.ResponseWriter, _ *http.Request, _ store.User) (ResolvedAPI, bool) {
			writeError(w, http.StatusNotFound, "not_found", "no such app")
			return ResolvedAPI{}, false
		}
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/web/apps/api/redeploy", nil))
	if rec.Code != http.StatusNotFound || svc.calls != 0 {
		t.Fatalf("resolve fail: status=%d calls=%d", rec.Code, svc.calls)
	}

	svc = &fakeRedeployService{dep: repositories.Deployment{ID: "d1"}}
	mux, _ = newRedeployRouterFixture(svc, defaultAPIResolved(), defaultUIResolved(), func(d *Dependencies) {
		d.CheckKube = func(w http.ResponseWriter) bool {
			writeError(w, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured")
			return false
		}
	})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/web/apps/api/redeploy", nil))
	if rec.Code != http.StatusServiceUnavailable || svc.calls != 0 {
		t.Fatalf("kube fail: status=%d calls=%d body=%s", rec.Code, svc.calls, rec.Body.String())
	}
}

func TestRedeployUIRouteSuccess(t *testing.T) {
	svc := &fakeRedeployService{dep: repositories.Deployment{ID: "d2"}}
	mux, state := newRedeployRouterFixture(svc, defaultAPIResolved(), defaultUIResolved(), nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/projects/web/apps/api/redeploy", nil))
	if rec.Code != http.StatusSeeOther || svc.calls != 1 || state.envCalls != 1 || state.redirects != 1 {
		t.Fatalf("status=%d calls=%d envCalls=%d redirects=%d", rec.Code, svc.calls, state.envCalls, state.redirects)
	}
	if len(state.flashes) != 1 || state.flashes[0] != "redeploy started" {
		t.Fatalf("flashes=%v", state.flashes)
	}
	if svc.gotA.ID != 10 || svc.gotE.ID != 2 || svc.gotBy != 7 {
		t.Fatalf("service args app=%+v env=%+v by=%d", svc.gotA, svc.gotE, svc.gotBy)
	}
}

func TestRedeployUIErrorMappings(t *testing.T) {
	cases := []struct {
		err    error
		status int
		msg    string
	}{
		{services.ErrAppEjected, http.StatusConflict, "app is ejected from luncur management"},
		{services.ErrNoDeployYet, http.StatusConflict, "app has not been deployed yet"},
		{services.ErrBuildUnavailable, http.StatusServiceUnavailable, "server has no data directory configured"},
		{errors.New("boom"), http.StatusInternalServerError, "internal error"},
	}
	for _, tc := range cases {
		svc := &fakeRedeployService{err: tc.err}
		mux, state := newRedeployRouterFixture(svc, defaultAPIResolved(), defaultUIResolved(), nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/projects/web/apps/api/redeploy", nil))
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.msg) {
			t.Fatalf("err=%v: status=%d body=%s", tc.err, rec.Code, rec.Body.String())
		}
		if len(state.flashes) != 0 || state.redirects != 0 {
			t.Fatalf("err=%v: flashed/redirected on error: flashes=%v redirects=%d", tc.err, state.flashes, state.redirects)
		}
	}
}

func TestRedeployUIGuardsStopBeforeService(t *testing.T) {
	svc := &fakeRedeployService{dep: repositories.Deployment{ID: "d1"}}
	mux, state := newRedeployRouterFixture(svc, defaultAPIResolved(), defaultUIResolved(), func(d *Dependencies) {
		d.CheckKubeUI = func(w http.ResponseWriter) bool {
			http.Error(w, "kubernetes is not configured", http.StatusServiceUnavailable)
			return false
		}
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/projects/web/apps/api/redeploy", nil))
	if rec.Code != http.StatusServiceUnavailable || svc.calls != 0 || state.envCalls != 0 {
		t.Fatalf("kube fail: status=%d calls=%d envCalls=%d", rec.Code, svc.calls, state.envCalls)
	}

	svc = &fakeRedeployService{dep: repositories.Deployment{ID: "d1"}}
	mux, _ = newRedeployRouterFixture(svc, defaultAPIResolved(), defaultUIResolved(), func(d *Dependencies) {
		d.ResolveUI = func(w http.ResponseWriter, _ *http.Request, _ store.User) (ResolvedUI, bool) {
			http.Error(w, "not found", http.StatusNotFound)
			return ResolvedUI{}, false
		}
	})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/projects/web/apps/api/redeploy", nil))
	if rec.Code != http.StatusNotFound || svc.calls != 0 {
		t.Fatalf("resolve fail: status=%d calls=%d", rec.Code, svc.calls)
	}

	svc = &fakeRedeployService{dep: repositories.Deployment{ID: "d1"}}
	mux, _ = newRedeployRouterFixture(svc, defaultAPIResolved(), defaultUIResolved(), func(d *Dependencies) {
		d.ResolveUIEnv = func(w http.ResponseWriter, _ repositories.Project, _ repositories.App) (repositories.Environment, bool) {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return repositories.Environment{}, false
		}
	})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/projects/web/apps/api/redeploy", nil))
	if rec.Code != http.StatusInternalServerError || svc.calls != 0 {
		t.Fatalf("env fail: status=%d calls=%d", rec.Code, svc.calls)
	}
}

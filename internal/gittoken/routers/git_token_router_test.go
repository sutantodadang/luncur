package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/gittoken/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeGitTokenService struct {
	setCalls   int
	clearCalls int
	app        services.App
	token      string
	setErr     error
	clearErr   error
}

func (f *fakeGitTokenService) Set(_ context.Context, app services.App, token string) error {
	f.setCalls++
	f.app = app
	f.token = token
	return f.setErr
}

func (f *fakeGitTokenService) Clear(_ context.Context, app services.App) error {
	f.clearCalls++
	f.app = app
	return f.clearErr
}

func newGitTokenRouterFixture(svc *fakeGitTokenService, app services.App, ok bool) *http.ServeMux {
	mux := http.NewServeMux()
	user := store.User{ID: 1}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed: func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
		},
		ResolveApp: func(w http.ResponseWriter, _ *http.Request, _ store.User) (services.App, bool) {
			if !ok {
				writeError(w, http.StatusNotFound, "not_found", "no such app")
				return services.App{}, false
			}
			return app, true
		},
	})
	return mux
}

func TestSetGitTokenRoutes(t *testing.T) {
	app := services.App{ID: 4, SourceType: "git"}
	for _, path := range []string{
		"/v1/projects/web/apps/api/git-token",
		"/v1/projects/web/envs/prod/apps/api/git-token",
	} {
		svc := &fakeGitTokenService{}
		mux := newGitTokenRouterFixture(svc, app, true)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{"token":"ghp_secret"}`)))
		if rec.Code != http.StatusNoContent || svc.setCalls != 1 || svc.app != app || svc.token != "ghp_secret" {
			t.Fatalf("%s: status=%d calls=%d app=%+v token=%q", path, rec.Code, svc.setCalls, svc.app, svc.token)
		}
	}
}

func TestDeleteGitTokenRoutes(t *testing.T) {
	app := services.App{ID: 4, SourceType: "git"}
	for _, path := range []string{
		"/v1/projects/web/apps/api/git-token",
		"/v1/projects/web/envs/prod/apps/api/git-token",
	} {
		svc := &fakeGitTokenService{}
		mux := newGitTokenRouterFixture(svc, app, true)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, path, nil))
		if rec.Code != http.StatusNoContent || svc.clearCalls != 1 || svc.app != app {
			t.Fatalf("%s: status=%d calls=%d app=%+v", path, rec.Code, svc.clearCalls, svc.app)
		}
	}
}

func TestSetGitTokenRejectsBadBodies(t *testing.T) {
	svc := &fakeGitTokenService{}
	mux := newGitTokenRouterFixture(svc, services.App{ID: 1, SourceType: "git"}, true)
	for _, tc := range []struct {
		body string
		msg  string
	}{
		{"{", "invalid JSON body"},
		{`{"token":""}`, "token is required"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/web/apps/api/git-token", strings.NewReader(tc.body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"bad_request"`) || !strings.Contains(rec.Body.String(), tc.msg) {
			t.Fatalf("body=%q status=%d resp=%s", tc.body, rec.Code, rec.Body.String())
		}
	}
	if svc.setCalls != 0 {
		t.Fatalf("service called %d times", svc.setCalls)
	}
}

func TestGitTokenErrorMappings(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
		msg    string
	}{
		{services.ErrAppEjected, http.StatusConflict, "app_ejected", "app is ejected from luncur management"},
		{services.ErrGitTokenNeedsGit, http.StatusBadRequest, "bad_request", "git token requires a git-source app"},
		{services.ErrSealerUnavailable, http.StatusServiceUnavailable, "sealer_unavailable", "sealer is not configured"},
		{errors.New("boom"), http.StatusInternalServerError, "internal", "internal error"},
	}
	for _, tc := range cases {
		svc := &fakeGitTokenService{setErr: tc.err}
		mux := newGitTokenRouterFixture(svc, services.App{ID: 1, SourceType: "git"}, true)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects/web/apps/api/git-token", strings.NewReader(`{"token":"x"}`)))
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) || !strings.Contains(rec.Body.String(), tc.msg) {
			t.Fatalf("err=%v: status=%d body=%s", tc.err, rec.Code, rec.Body.String())
		}
	}

	svc := &fakeGitTokenService{clearErr: services.ErrAppEjected}
	mux := newGitTokenRouterFixture(svc, services.App{ID: 1, SourceType: "git"}, true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/projects/web/apps/api/git-token", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"app_ejected"`) {
		t.Fatalf("delete error status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestGitTokenRoutesStopWhenAppResolutionFails(t *testing.T) {
	svc := &fakeGitTokenService{}
	mux := newGitTokenRouterFixture(svc, services.App{}, false)
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		var body *strings.Reader
		if method == http.MethodPut {
			body = strings.NewReader(`{"token":"x"}`)
		} else {
			body = strings.NewReader("")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/v1/projects/web/apps/api/git-token", body))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such app") {
			t.Fatalf("method=%s status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}
	if svc.setCalls != 0 || svc.clearCalls != 0 {
		t.Fatalf("service called: set=%d clear=%d", svc.setCalls, svc.clearCalls)
	}
}

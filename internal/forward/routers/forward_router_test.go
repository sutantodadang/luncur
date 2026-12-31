package routers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/forward/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeForwardService struct {
	services.Service
	allow        bool
	verifyID     int64
	verifyOK     bool
	appNamespace string
	nsErr        error
	proxyTarget  *url.URL
	dialErr      error
	publishErr   error
	published    string
}

func (f *fakeForwardService) TunnelAddress(a store.App, env store.Environment) string {
	return a.Name + "." + env.Namespace + ":80"
}
func (f *fakeForwardService) Dial(context.Context, string) (net.Conn, error) {
	return nil, f.dialErr
}
func (f *fakeForwardService) Allow(string) bool { return f.allow }
func (f *fakeForwardService) VerifyToken(string) (int64, bool) {
	return f.verifyID, f.verifyOK
}
func (f *fakeForwardService) MintSessionToken(int64) string { return "session" }
func (f *fakeForwardService) MintHandoffToken(int64) string { return "handoff" }
func (f *fakeForwardService) AppNamespace(context.Context, store.App) (string, error) {
	return f.appNamespace, f.nsErr
}
func (f *fakeForwardService) ProxyTarget(store.Project, store.App) *url.URL {
	return f.proxyTarget
}
func (f *fakeForwardService) PublishRoute(_ context.Context, p store.Project, a store.App) (string, error) {
	if f.publishErr != nil {
		return "", f.publishErr
	}
	return a.Name + "--" + p.Name + ".example.com", nil
}

func newForwardRouterFixture(svc *fakeForwardService) *http.ServeMux {
	mux := http.NewServeMux()
	wrap := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, store.User{ID: 1}) }
	}
	p := store.Project{ID: 1, Name: "p"}
	env := store.Environment{ID: 2, Name: "prod", Namespace: "ns"}
	app := store.App{ID: 3, Name: "api", Port: 3000}
	NewRouter(Dependencies{
		Service: svc,
		Authed:  wrap,
		UIPage:  wrap,
		ResolveEnv: func(http.ResponseWriter, *http.Request, store.User) (store.Project, store.Environment, bool) {
			return p, env, true
		},
		ResolveApp: func(http.ResponseWriter, store.Project, store.Environment, string) (store.App, bool) {
			return app, true
		},
		ResolveUIProject: func(http.ResponseWriter, *http.Request, store.User) (store.Project, bool) {
			return p, true
		},
		ResolveUIApp: func(http.ResponseWriter, *http.Request, store.Project) (store.App, bool) {
			return app, true
		},
	}).RegisterRoutes(mux)
	return mux
}

func TestForwardTunnelRoutes(t *testing.T) {
	svc := &fakeForwardService{}
	mux := newForwardRouterFixture(svc)

	for _, path := range []string{
		"/v1/projects/p/apps/api/forward?port=9999",
		"/v1/projects/p/envs/prod/apps/api/forward?port=9999",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"bad_port"`) {
			t.Fatalf("%s bad port: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/apps/api/forward?port=3000", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"bad_upgrade"`) {
		t.Fatalf("missing upgrade: status=%d body=%s", rec.Code, rec.Body.String())
	}

	svc.dialErr = errors.New("refused")
	req := httptest.NewRequest(http.MethodGet, "/v1/projects/p/apps/api/forward?port=3000", nil)
	req.Header.Set("Upgrade", "luncur-tunnel/1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), `"dial_failed"`) {
		t.Fatalf("dial failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestUIOpenAndForwardHost(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello from app"))
	}))
	defer backend.Close()
	backendURL, _ := url.Parse(backend.URL)

	svc := &fakeForwardService{allow: true, proxyTarget: backendURL}
	mux := newForwardRouterFixture(svc)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	ts := httptest.NewServer(mux)
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/ui/projects/p/apps/api/open", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("open status = %d", resp.StatusCode)
	}
	wantLoc := "http://api--p.example.com" + services.AuthPath + "?t=handoff"
	if loc := resp.Header.Get("Location"); loc != wantLoc {
		t.Fatalf("location = %q want %q", loc, wantLoc)
	}

	svc.publishErr = errors.New("apply failed")
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/ui/projects/p/apps/api/open", nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("open publish error status = %d", resp.StatusCode)
	}

	// Host proxy auth flow via HandleForwardHost.
	rt := NewRouter(Dependencies{Service: svc})
	p := store.Project{ID: 1, Name: "p"}
	a := store.App{ID: 3, Name: "api"}

	// bad handoff token -> 403
	svc.verifyOK = false
	rec := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, services.AuthPath+"?t=bad", nil)
	rt.HandleForwardHost(rec, req, p, a)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad token status = %d", rec.Code)
	}

	// valid handoff -> 303 + cookie
	svc.verifyOK, svc.verifyID = true, a.ID
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, services.AuthPath+"?t=ok", nil)
	rt.HandleForwardHost(rec, req, p, a)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("handoff status = %d", rec.Code)
	}
	found := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == services.CookieName {
			found = true
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("cookie flags = %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("no session cookie set")
	}

	// no cookie -> 401
	rec = httptest.NewRecorder()
	rt.HandleForwardHost(rec, httptest.NewRequest(http.MethodGet, "/", nil), p, a)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no cookie status = %d", rec.Code)
	}

	// valid cookie -> proxied body
	svc.appNamespace = "ns"
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: services.CookieName, Value: "session"})
	rt.HandleForwardHost(rec, req, p, a)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello from app" {
		t.Fatalf("proxy status=%d body=%q", rec.Code, rec.Body.String())
	}

	// namespace resolution failure -> 500
	svc.nsErr = errors.New("no env")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: services.CookieName, Value: "session"})
	rt.HandleForwardHost(rec, req, p, a)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("namespace error status = %d", rec.Code)
	}
}

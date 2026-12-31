package routers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/mlflowproxy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeMLflowProxyService struct {
	target  *url.URL
	err     error
	gotNS   string
	gotName string
	gotUser store.User
	calls   int
}

func (f *fakeMLflowProxyService) Resolve(_ context.Context, ns, name string, u store.User) (*url.URL, error) {
	f.calls++
	f.gotNS, f.gotName, f.gotUser = ns, name, u
	return f.target, f.err
}

func newMLflowRouterFixture(svc *fakeMLflowProxyService, uiUser func(*http.Request) (store.User, bool)) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ui/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	NewRouter(Dependencies{Service: svc, UIUser: uiUser}).RegisterRoutes(mux)
	return mux
}

func TestMLflowUIRoutesProxy(t *testing.T) {
	var gotMethod, gotPath, gotBody string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotMethod, gotPath, gotBody = r.Method, r.URL.Path, string(b)
		w.Write([]byte("proxied"))
	}))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)

	svc := &fakeMLflowProxyService{target: target}
	user := store.User{ID: 7, Email: "a@example.com"}
	mux := newMLflowRouterFixture(svc, func(*http.Request) (store.User, bool) { return user, true })

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/mlflow/proj-ns/track1/assets/foo.js", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "proxied" {
		t.Fatalf("GET status=%d body=%q", rec.Code, rec.Body.String())
	}
	if svc.gotNS != "proj-ns" || svc.gotName != "track1" || svc.gotUser.ID != 7 {
		t.Fatalf("resolve args = (%q,%q,%+v)", svc.gotNS, svc.gotName, svc.gotUser)
	}
	if gotMethod != http.MethodGet || gotPath != "/ui/mlflow/proj-ns/track1/assets/foo.js" {
		t.Fatalf("backend got %s %s", gotMethod, gotPath)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/ui/mlflow/proj-ns/track1/ajax-api/2.0/mlflow/runs/search", strings.NewReader(`{"x":1}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "proxied" {
		t.Fatalf("POST status=%d body=%q", rec.Code, rec.Body.String())
	}
	if gotMethod != http.MethodPost || gotBody != `{"x":1}` {
		t.Fatalf("backend got %s body=%q", gotMethod, gotBody)
	}
	if svc.calls != 2 {
		t.Fatalf("service calls = %d", svc.calls)
	}
}

func TestMLflowUIAuthAndErrors(t *testing.T) {
	svc := &fakeMLflowProxyService{}
	mux := newMLflowRouterFixture(svc, func(*http.Request) (store.User, bool) { return store.User{}, false })

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/mlflow/proj-ns/track1/", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/login" {
		t.Fatalf("unauth status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if svc.calls != 0 {
		t.Fatalf("unauth service calls = %d", svc.calls)
	}

	authed := func(*http.Request) (store.User, bool) { return store.User{ID: 1}, true }
	svc.err = services.ErrNotFound
	mux = newMLflowRouterFixture(svc, authed)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/mlflow/proj-ns/track1/", nil))
	if rec.Code != http.StatusNotFound || rec.Body.String() != "not found\n" {
		t.Fatalf("not found status=%d body=%q", rec.Code, rec.Body.String())
	}

	svc.err = errors.New("boom")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/mlflow/proj-ns/track1/", nil))
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error\n" {
		t.Fatalf("internal status=%d body=%q", rec.Code, rec.Body.String())
	}
}

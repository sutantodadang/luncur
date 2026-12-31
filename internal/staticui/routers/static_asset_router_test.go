package routers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sutantodadang/luncur/internal/staticui/services"
)

type fakeStaticService struct {
	asset services.Asset
	err   error
	got   string
}

func (f *fakeStaticService) Asset(name string) (services.Asset, error) {
	f.got = name
	return f.asset, f.err
}

func (f *fakeStaticService) Hash() string { return "hash" }

func newStaticRouterFixture(svc services.Service) *http.ServeMux {
	mux := http.NewServeMux()
	NewRouter(Dependencies{Service: svc}).RegisterRoutes(mux)
	return mux
}

func TestStaticRouteServesAsset(t *testing.T) {
	svc := &fakeStaticService{asset: services.Asset{
		Name:         "app.css",
		ContentType:  "text/css; charset=utf-8",
		CacheControl: services.CacheControl,
		ETag:         `"abc"`,
		Data:         []byte("body{}"),
	}}
	rec := httptest.NewRecorder()
	newStaticRouterFixture(svc).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/static/app.css", nil))

	if rec.Code != http.StatusOK || rec.Body.String() != "body{}" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if svc.got != "app.css" {
		t.Fatalf("lookup name = %q", svc.got)
	}
	if rec.Header().Get("Content-Type") != "text/css; charset=utf-8" ||
		rec.Header().Get("Cache-Control") != "public, max-age=86400" ||
		rec.Header().Get("ETag") != `"abc"` {
		t.Fatalf("headers = %v", rec.Header())
	}
}

func TestStaticRouteNotFoundAndMethod(t *testing.T) {
	svc := &fakeStaticService{err: services.ErrNotFound}
	mux := newStaticRouterFixture(svc)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/static/missing.css", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/static/app.css", strings.NewReader("")))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d", rec.Code)
	}

	realSvc := services.NewService(services.Dependencies{Assets: fstest.MapFS{
		"static/app.css": {Data: []byte("body{}")},
	}})
	rec = httptest.NewRecorder()
	newStaticRouterFixture(realSvc).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/static/app.css", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("real service response = %d %v", rec.Code, rec.Header())
	}
}

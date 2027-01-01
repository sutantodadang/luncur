package routers

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/addonrestore/repositories"
	"github.com/sutantodadang/luncur/internal/addonrestore/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeRestoreService struct {
	addon repositories.Addon
	err   error
	dump  []byte
}

func (f *fakeRestoreService) Prepare(context.Context, int64, string) (repositories.Addon, error) {
	return f.addon, f.err
}
func (f *fakeRestoreService) Restore(_ context.Context, _ repositories.Addon, dump []byte) error {
	f.dump = dump
	return f.err
}

func newRestoreRouterFixture(svc *fakeRestoreService) *http.ServeMux {
	mux := http.NewServeMux()
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, store.User{ID: 1}) }
	}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  authed,
		ResolveProjectWrite: func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool) {
			return repositories.Project{ID: 1, Name: "p"}, true
		},
		CheckKube: func(http.ResponseWriter) bool { return true },
	})
	return mux
}

func multipartDump(t *testing.T, data []byte, include bool) (*http.Request, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if include {
		fw, err := mw.CreateFormFile("dump", "dump.sql")
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(data)
	}
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/projects/p/addons/db/restore", &buf)
	return req, mw.FormDataContentType()
}

func TestRestoreAddonRoute(t *testing.T) {
	svc := &fakeRestoreService{addon: repositories.Addon{ID: 1, Name: "db", Type: "postgres"}}
	mux := newRestoreRouterFixture(svc)
	req, ct := multipartDump(t, []byte("PGDUMP"), true)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"restored":"db"`) || string(svc.dump) != "PGDUMP" {
		t.Fatalf("status=%d body=%s dump=%q", rec.Code, rec.Body.String(), svc.dump)
	}
	req, ct = multipartDump(t, []byte(""), true)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty dump status=%d", rec.Code)
	}
	req, ct = multipartDump(t, nil, false)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing dump status=%d", rec.Code)
	}
	svc.err = services.ErrUnsupported
	req, ct = multipartDump(t, []byte("X"), true)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unsupported") {
		t.Fatalf("unsupported status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrNotFound
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("not found status=%d", rec.Code)
	}
	svc.err = services.ErrExecUnavailable
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("exec status=%d", rec.Code)
	}
}

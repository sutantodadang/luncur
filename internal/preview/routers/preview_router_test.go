package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/preview/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakePreviewService struct {
	services.Service
	secret   string
	err      error
	previews []map[string]any
	deleted  string
}

func (f *fakePreviewService) EnableProjectWebhook(context.Context, store.Project) (string, error) {
	return f.secret, f.err
}
func (f *fakePreviewService) AuthenticateProjectWebhook(context.Context, string, http.Header, []byte) (store.Project, error) {
	if f.err != nil {
		return store.Project{}, f.err
	}
	return store.Project{ID: 1, Name: "p"}, nil
}
func (f *fakePreviewService) ListPreviews(context.Context, store.Project) ([]map[string]any, error) {
	return f.previews, f.err
}
func (f *fakePreviewService) DeletePreview(_ context.Context, _ store.Project, name string) error {
	f.deleted = name
	return f.err
}
func (f *fakePreviewService) RouteBranch(context.Context, store.Project, string, bool) error {
	return f.err
}

func newPreviewRouterFixture(svc *fakePreviewService) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	flashes := []string{}
	wrap := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, store.User{ID: 1}) }
	}
	p := store.Project{ID: 1, Name: "p"}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  wrap,
		UIPage:  wrap,
		ResolveProjectRead: func(http.ResponseWriter, *http.Request, store.User) (store.Project, bool) {
			return p, true
		},
		ResolveProjectWrite: func(http.ResponseWriter, *http.Request, store.User) (store.Project, bool) {
			return p, true
		},
		CheckKube: func(http.ResponseWriter) bool { return true },
		Flash:     func(_ http.ResponseWriter, _, msg string) { flashes = append(flashes, msg) },
	})
	return mux, &flashes
}

func TestPreviewRoutes(t *testing.T) {
	svc := &fakePreviewService{secret: "abcd", previews: []map[string]any{{"name": "pr1"}}}
	mux, flashes := newPreviewRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/webhook/secret", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"secret":"abcd"`) || !strings.Contains(rec.Body.String(), `/v1/projects/p/webhook`) {
		t.Fatalf("secret status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/previews", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"pr1"`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrUnauthorized
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/webhook", strings.NewReader(`{}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", rec.Code)
	}
	svc.err = services.ErrNoPreview
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/projects/p/previews/nope", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such preview environment") {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = nil
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/projects/p/previews/pr1", nil))
	if rec.Code != http.StatusNoContent || svc.deleted != "pr1" {
		t.Fatalf("delete success status=%d deleted=%q", rec.Code, svc.deleted)
	}
	req := httptest.NewRequest(http.MethodPost, "/ui/projects/p/previews/delete", strings.NewReader("name=pr1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(*flashes) != 1 {
		t.Fatalf("ui delete status=%d flashes=%v", rec.Code, *flashes)
	}
}

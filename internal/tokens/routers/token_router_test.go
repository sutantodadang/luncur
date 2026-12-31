package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/tokens/repositories"
	"github.com/sutantodadang/luncur/internal/tokens/services"
)

type fakeTokenService struct {
	tokens    []repositories.TokenInfo
	listErr   error
	revokeErr error
	revoked   int64
}

func (f *fakeTokenService) CreateAPI(context.Context, int64, string) (string, error) { return "", nil }
func (f *fakeTokenService) CreateSession(context.Context, int64, string) (string, error) {
	return "", nil
}
func (f *fakeTokenService) Authenticate(context.Context, string) (repositories.User, error) {
	return repositories.User{}, nil
}
func (f *fakeTokenService) List(context.Context, int64) ([]repositories.TokenInfo, error) {
	return f.tokens, f.listErr
}
func (f *fakeTokenService) Revoke(_ context.Context, _ int64, id int64) error {
	f.revoked = id
	return f.revokeErr
}

type tokenRouterFixture struct {
	mux      *http.ServeMux
	rendered map[string]any
	flash    []string
}

func newTokenRouterFixture(svc *fakeTokenService) *tokenRouterFixture {
	f := &tokenRouterFixture{mux: http.NewServeMux()}
	user := store.User{ID: 1, Email: "a@b.co", Role: "member"}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	RegisterRoutes(f.mux, Dependencies{
		Service: svc,
		Authed:  authed,
		UIPage:  authed,
		RenderPage: func(_ http.ResponseWriter, _ *http.Request, _ string, data any) {
			f.rendered, _ = data.(map[string]any)
		},
		CSRF: func(http.ResponseWriter, *http.Request) string { return "csrf" },
		Flash: func(_ http.ResponseWriter, kind, msg string) {
			f.flash = []string{kind, msg}
		},
	})
	return f
}

func TestTokenAPIRoutes(t *testing.T) {
	svc := &fakeTokenService{tokens: []repositories.TokenInfo{{ID: 2, Name: "laptop", ExpiresAt: "2027-01-01 00:00:00"}}}
	f := newTokenRouterFixture(svc)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/tokens", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"laptop"`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.listErr = errors.New("db down")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/tokens", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("list failure status=%d", rec.Code)
	}
	svc.listErr = nil
	svc.revokeErr = services.ErrNotFound
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/tokens/9", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("revoke missing status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/tokens/bad", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("revoke bad id status=%d", rec.Code)
	}
	svc.revokeErr = nil
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/tokens/9", nil))
	if rec.Code != http.StatusNoContent || svc.revoked != 9 {
		t.Fatalf("revoke status=%d id=%d", rec.Code, svc.revoked)
	}
}

func TestTokenUIRoutes(t *testing.T) {
	svc := &fakeTokenService{tokens: []repositories.TokenInfo{{ID: 1, Name: "laptop"}}}
	f := newTokenRouterFixture(svc)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/tokens", nil))
	if rec.Code != http.StatusOK || f.rendered["Tokens"] == nil {
		t.Fatalf("ui list status=%d rendered=%+v", rec.Code, f.rendered)
	}
	svc.listErr = errors.New("boom")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/tokens", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("ui list failure status=%d", rec.Code)
	}
	svc.listErr = nil
	form := url.Values{"id": {"7"}}
	req := httptest.NewRequest(http.MethodPost, "/ui/tokens/revoke", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || svc.revoked != 7 || len(f.flash) != 2 {
		t.Fatalf("ui revoke status=%d id=%d flash=%+v", rec.Code, svc.revoked, f.flash)
	}
}

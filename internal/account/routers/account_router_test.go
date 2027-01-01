package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/account/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeAccountService struct {
	changeErr error
	email     string
	adminErr  error
}

func (f *fakeAccountService) ChangePassword(context.Context, int64, string, string, string) error {
	return f.changeErr
}
func (f *fakeAccountService) ChangeEmail(context.Context, int64, string, string, string) (string, error) {
	if f.email != "" {
		return f.email, f.changeErr
	}
	if f.changeErr != nil {
		return "", f.changeErr
	}
	return "new@b.co", nil
}
func (f *fakeAccountService) AdminSetPassword(context.Context, int64, string) error {
	return f.adminErr
}

func newAccountRouterFixture(svc *fakeAccountService, admin bool) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	flash := []string{}
	user := store.User{ID: 1, Email: "me@b.co", Role: "admin"}
	if !admin {
		user.Role = "member"
	}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	adminOnly := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if user.Role != "admin" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next(w, r, user)
		}
	}
	RegisterRoutes(mux, Dependencies{
		Service:   svc,
		Authed:    authed,
		AdminOnly: adminOnly,
		UIPage:    authed,
		UIAdmin: func(w http.ResponseWriter, u store.User) bool {
			if u.Role != "admin" {
				http.Error(w, "not found", http.StatusNotFound)
				return false
			}
			return true
		},
		RenderPage: func(http.ResponseWriter, *http.Request, string, any) {},
		CSRF:       func(http.ResponseWriter, *http.Request) string { return "csrf" },
		Flash:      func(_ http.ResponseWriter, _, msg string) { flash = append(flash, msg) },
	})
	return mux, &flash
}

func TestAccountAPIRoutes(t *testing.T) {
	svc := &fakeAccountService{}
	mux, _ := newAccountRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/me/password", strings.NewReader(`{"old_password":"old","new_password":"newpassword1"}`)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("password status=%d", rec.Code)
	}
	svc.changeErr = services.ErrAuthFailed
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/me/password", strings.NewReader(`{}`)))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "wrong_password") {
		t.Fatalf("wrong password status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.changeErr = &services.ValidationError{Message: "password too short"}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/me/password", strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("validation status=%d", rec.Code)
	}
	svc.changeErr = nil
	svc.email = "new@b.co"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/me/email", strings.NewReader(`{"password":"pw123456","email":"New@B.co"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"email":"new@b.co"`) {
		t.Fatalf("email status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.changeErr = services.ErrEmailTaken
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/me/email", strings.NewReader(`{}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("taken status=%d", rec.Code)
	}
	svc.changeErr = nil
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/users/2/password", strings.NewReader(`{"password":"newpassword1"}`)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin reset status=%d", rec.Code)
	}
	svc.adminErr = services.ErrNotFound
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/users/2/password", strings.NewReader(`{"password":"newpassword1"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("admin missing status=%d", rec.Code)
	}
	svc.adminErr = nil
	mux, _ = newAccountRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/users/2/password", strings.NewReader(`{}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member admin reset status=%d", rec.Code)
	}
}

func TestAccountUIRoutes(t *testing.T) {
	svc := &fakeAccountService{}
	mux, flash := newAccountRouterFixture(svc, true)
	form := url.Values{"old": {"old"}, "new": {"newpassword1"}}
	req := httptest.NewRequest(http.MethodPost, "/ui/account/password", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/account?ok=password" || len(*flash) == 0 {
		t.Fatalf("ui password status=%d loc=%s", rec.Code, rec.Header().Get("Location"))
	}
	svc.changeErr = errors.New("boom")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("ui password failure status=%d", rec.Code)
	}
	mux, _ = newAccountRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/users/password", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("member ui reset status=%d", rec.Code)
	}
}

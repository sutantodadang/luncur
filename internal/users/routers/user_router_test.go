package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/users/repositories"
	"github.com/sutantodadang/luncur/internal/users/services"
)

type fakeUserService struct {
	user repositories.User
	list []repositories.User
	err  error
}

func (f *fakeUserService) Create(context.Context, string, string, string) (repositories.User, error) {
	return f.user, f.err
}
func (f *fakeUserService) List(context.Context) ([]repositories.User, error) { return f.list, f.err }
func (f *fakeUserService) Delete(context.Context, int64) error               { return f.err }

func newUsersRouterFixture(svc *fakeUserService) (*http.ServeMux, *[]string, *map[string]any) {
	mux := http.NewServeMux()
	flashes := []string{}
	page := map[string]any{}
	user := store.User{ID: 1, Email: "root@b.co", Role: "admin"}
	wrap := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	RegisterRoutes(mux, Dependencies{
		Service:     svc,
		Authed:      wrap,
		AdminOnly:   wrap,
		UIPage:      wrap,
		UIAdmin:     func(http.ResponseWriter, store.User) bool { return true },
		ListInvites: func(context.Context) ([]InviteRow, error) { return []InviteRow{{Token: "t", Role: "member"}}, nil },
		RenderPage:  func(_ http.ResponseWriter, _ *http.Request, _ string, data any) { page = data.(map[string]any) },
		CSRF:        func(http.ResponseWriter, *http.Request) string { return "csrf" },
		Flash:       func(_ http.ResponseWriter, _, msg string) { flashes = append(flashes, msg) },
	})
	return mux, &flashes, &page
}

func TestUserAPIRoutes(t *testing.T) {
	svc := &fakeUserService{user: repositories.User{ID: 2, Email: "new@b.co", Role: "member"}, list: []repositories.User{{ID: 1, Email: "root@b.co", Role: "admin"}}}
	mux, _, _ := newUsersRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/me", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"email":"root@b.co"`) {
		t.Fatalf("me status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/users", strings.NewReader(`{"email":"new@b.co","password":"pw123456","role":"member"}`)))
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"id":2`) {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrEmailTaken
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/users", strings.NewReader(`{"email":"new@b.co","password":"pw123456","role":"member"}`)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "email_taken") {
		t.Fatalf("duplicate status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = &services.ValidationError{Message: "invalid role"}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/users", strings.NewReader(`{"email":"x@b.co","password":"pw123456","role":"bad"}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid role") {
		t.Fatalf("validation status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = nil
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/users", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"email":"root@b.co"`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/users/1", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "cannot delete yourself") {
		t.Fatalf("self delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/users/2", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d", rec.Code)
	}
}

func TestUserUIRoutes(t *testing.T) {
	svc := &fakeUserService{list: []repositories.User{{ID: 1, Email: "root@b.co", Role: "admin"}}}
	mux, flashes, page := newUsersRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/users?pw=ok", nil))
	if (*page)["PwNote"] != "password updated" || (*page)["CSRF"] != "csrf" {
		t.Fatalf("page = %#v", *page)
	}
	req := httptest.NewRequest(http.MethodPost, "/ui/users/delete", strings.NewReader(url.Values{"id": {"2"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(*flashes) != 1 {
		t.Fatalf("ui delete status=%d flashes=%v", rec.Code, *flashes)
	}
}

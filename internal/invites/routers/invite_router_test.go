package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/invites/repositories"
	"github.com/sutantodadang/luncur/internal/invites/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeInviteService struct {
	invites   []repositories.Invite
	createErr error
	listErr   error
	revokeErr error
	revoked   string
}

func (f *fakeInviteService) Create(_ context.Context, role string, by int64) (repositories.Invite, error) {
	if f.createErr != nil {
		return repositories.Invite{}, f.createErr
	}
	return repositories.Invite{Token: "tok", Role: role, CreatedBy: by}, nil
}
func (f *fakeInviteService) List(context.Context) ([]repositories.Invite, error) {
	return f.invites, f.listErr
}
func (f *fakeInviteService) GetValid(context.Context, string) (repositories.Invite, error) {
	return repositories.Invite{}, nil
}
func (f *fakeInviteService) MarkUsed(context.Context, string, int64) error { return nil }
func (f *fakeInviteService) Revoke(_ context.Context, token string) error {
	f.revoked = token
	return f.revokeErr
}

type inviteRouterFixture struct {
	mux      *http.ServeMux
	rendered map[string]any
	flash    []string
	emailed  string
	mailErr  error
}

func newInviteRouterFixture(svc *fakeInviteService, admin bool) *inviteRouterFixture {
	f := &inviteRouterFixture{mux: http.NewServeMux()}
	user := store.User{ID: 1, Role: "admin"}
	if !admin {
		user.Role = "member"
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
	uiPage := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	RegisterRoutes(f.mux, Dependencies{
		Service:   svc,
		AdminOnly: adminOnly,
		UIPage:    uiPage,
		UIAdmin: func(w http.ResponseWriter, u store.User) bool {
			if u.Role != "admin" {
				http.Error(w, "not found", http.StatusNotFound)
				return false
			}
			return true
		},
		Flash: func(_ http.ResponseWriter, _, msg string) { f.flash = append(f.flash, msg) },
		EmailInvite: func(_ *http.Request, addr string, _ repositories.Invite) error {
			f.emailed = addr
			return f.mailErr
		},
	})
	return f
}

func TestInviteAPIRoutes(t *testing.T) {
	svc := &fakeInviteService{invites: []repositories.Invite{{Token: "abc", Role: "member"}}}
	f := newInviteRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/invites", strings.NewReader(`{"role":"member","email":"new@b.co"}`)))
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"emailed":true`) || f.emailed != "new@b.co" {
		t.Fatalf("create status=%d body=%s emailed=%s", rec.Code, rec.Body.String(), f.emailed)
	}
	f.mailErr = errors.New("smtp down")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/invites", strings.NewReader(`{"email":"new@b.co"}`)))
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"emailed":false`) || !strings.Contains(rec.Body.String(), "smtp down") {
		t.Fatalf("mail failure status=%d body=%s", rec.Code, rec.Body.String())
	}
	f.mailErr = nil
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/invites", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"token":"abc"`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.listErr = errors.New("db down")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/invites", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("list failure status=%d", rec.Code)
	}
	svc.listErr = nil
	svc.revokeErr = services.ErrNotFound
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/invites/abc", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("revoke missing status=%d", rec.Code)
	}
	svc.revokeErr = nil
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/invites/abc", nil))
	if rec.Code != http.StatusNoContent || svc.revoked != "abc" {
		t.Fatalf("revoke status=%d token=%s", rec.Code, svc.revoked)
	}
	f = newInviteRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/invites", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member status=%d", rec.Code)
	}
}

func TestInviteUIRoutes(t *testing.T) {
	svc := &fakeInviteService{}
	f := newInviteRouterFixture(svc, true)
	form := url.Values{"role": {"member"}, "email": {"new@b.co"}}
	req := httptest.NewRequest(http.MethodPost, "/ui/users/invite", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/users?mail=sent" || len(f.flash) == 0 {
		t.Fatalf("ui create status=%d loc=%s flash=%+v", rec.Code, rec.Header().Get("Location"), f.flash)
	}
	form = url.Values{"token": {"abc"}}
	req = httptest.NewRequest(http.MethodPost, "/ui/users/invite/revoke", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || svc.revoked != "abc" {
		t.Fatalf("ui revoke status=%d token=%s", rec.Code, svc.revoked)
	}
	f = newInviteRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/users/invite", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("member ui status=%d", rec.Code)
	}
}

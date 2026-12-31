package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/sshkeys/repositories"
	"github.com/sutantodadang/luncur/internal/sshkeys/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeSSHKeyService struct {
	keys      []repositories.SSHKey
	addErr    error
	listErr   error
	deleteErr error
	added     []string
	deleted   int64
}

func (f *fakeSSHKeyService) Add(_ context.Context, userID int64, name, publicKey string) (repositories.SSHKey, error) {
	if f.addErr != nil {
		return repositories.SSHKey{}, f.addErr
	}
	f.added = []string{name, publicKey}
	return repositories.SSHKey{ID: 3, UserID: userID, Name: name, Fingerprint: "SHA256:fp"}, nil
}
func (f *fakeSSHKeyService) List(context.Context, int64) ([]repositories.SSHKey, error) {
	return f.keys, f.listErr
}
func (f *fakeSSHKeyService) Delete(_ context.Context, _ int64, id int64) error {
	f.deleted = id
	return f.deleteErr
}
func (f *fakeSSHKeyService) UserForFingerprint(context.Context, string) (repositories.User, error) {
	return repositories.User{}, nil
}

type sshRouterFixture struct {
	mux      *http.ServeMux
	service  *fakeSSHKeyService
	rendered map[string]any
	flash    []string
}

func newSSHRouterFixture(service *fakeSSHKeyService) *sshRouterFixture {
	f := &sshRouterFixture{mux: http.NewServeMux(), service: service}
	user := store.User{ID: 1, Email: "a@b.co", Role: "member"}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	RegisterRoutes(f.mux, Dependencies{
		Service: service,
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

func TestSSHKeyAPIRoutes(t *testing.T) {
	svc := &fakeSSHKeyService{}
	f := newSSHRouterFixture(svc)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ssh-keys", strings.NewReader(`{"name":"laptop","public_key":"ssh-ed25519 AAAA"}`)))
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"fingerprint":"SHA256:fp"`) {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ssh-keys", strings.NewReader(`{"public_key":"garbage"}`)))
	if rec.Code != http.StatusCreated || svc.added[0] != "key" {
		t.Fatalf("default name status=%d added=%+v", rec.Code, svc.added)
	}
	svc.addErr = services.ErrDuplicateKey
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ssh-keys", strings.NewReader(`{"public_key":"x"}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "already registered") {
		t.Fatalf("add failure status=%d body=%s", rec.Code, rec.Body.String())
	}

	svc.keys = []repositories.SSHKey{{ID: 4, Name: "laptop", Fingerprint: "SHA256:fp"}}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/ssh-keys", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"laptop"`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.listErr = errors.New("db down")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/ssh-keys", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("list failure status=%d", rec.Code)
	}
	svc.listErr = nil
	svc.deleteErr = services.ErrNotFound
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/ssh-keys/4", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/ssh-keys/bad", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete bad id status=%d", rec.Code)
	}
	svc.deleteErr = nil
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/ssh-keys/4", nil))
	if rec.Code != http.StatusNoContent || svc.deleted != 4 {
		t.Fatalf("delete status=%d id=%d", rec.Code, svc.deleted)
	}
}

func TestSSHKeyUIRoutes(t *testing.T) {
	svc := &fakeSSHKeyService{keys: []repositories.SSHKey{{ID: 1, Name: "laptop"}}}
	f := newSSHRouterFixture(svc)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/sshkeys", nil))
	if rec.Code != http.StatusOK || f.rendered["Keys"] == nil {
		t.Fatalf("ui list status=%d rendered=%+v", rec.Code, f.rendered)
	}
	form := url.Values{"name": {"work"}, "public_key": {"ssh-ed25519 AAAA"}}
	req := httptest.NewRequest(http.MethodPost, "/ui/sshkeys", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(f.flash) != 2 || f.flash[1] != "ssh key added" {
		t.Fatalf("ui add status=%d flash=%+v", rec.Code, f.flash)
	}
	svc.addErr = errors.New("invalid public key")
	req = httptest.NewRequest(http.MethodPost, "/ui/sshkeys", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ui add invalid status=%d", rec.Code)
	}
	svc.addErr = nil
	form = url.Values{"id": {"9"}}
	req = httptest.NewRequest(http.MethodPost, "/ui/sshkeys/delete", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || svc.deleted != 9 {
		t.Fatalf("ui delete status=%d deleted=%d", rec.Code, svc.deleted)
	}
}

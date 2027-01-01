package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeBackupService struct {
	backups   []repositories.Backup
	createErr error
	listErr   error
	pruneErr  error
	removed   int
}

func (f *fakeBackupService) Create(context.Context, bool) (repositories.Backup, []string, error) {
	if f.createErr != nil {
		return repositories.Backup{}, nil, f.createErr
	}
	return repositories.Backup{ID: 1, Path: "/data/backups/a.tar.gz", SizeBytes: 10}, []string{"warn"}, nil
}
func (f *fakeBackupService) List(context.Context) ([]repositories.Backup, error) {
	return f.backups, f.listErr
}
func (f *fakeBackupService) Prune(context.Context) (int, error) { return f.removed, f.pruneErr }
func (f *fakeBackupService) ScheduledDue(context.Context) (bool, error) {
	return false, nil
}
func (f *fakeBackupService) DumpAddon(context.Context, repositories.Addon) ([]byte, string, error) {
	return nil, "", nil
}
func (f *fakeBackupService) RestoreAddon(context.Context, repositories.Addon, []byte) error {
	return nil
}
func (f *fakeBackupService) AddonNamespace(context.Context, repositories.Addon) (string, error) {
	return "", nil
}

type backupRouterFixture struct {
	mux      *http.ServeMux
	rendered map[string]any
	flash    []string
}

func newBackupRouterFixture(svc *fakeBackupService, admin bool) *backupRouterFixture {
	f := &backupRouterFixture{mux: http.NewServeMux()}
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
		RenderPage: func(_ http.ResponseWriter, _ *http.Request, _ string, data any) {
			f.rendered, _ = data.(map[string]any)
		},
		CSRF:  func(http.ResponseWriter, *http.Request) string { return "csrf" },
		Flash: func(_ http.ResponseWriter, _, msg string) { f.flash = append(f.flash, msg) },
	})
	return f
}

func TestBackupAPIRoutesSuccessAndFailure(t *testing.T) {
	svc := &fakeBackupService{backups: []repositories.Backup{{ID: 2, Path: "/data/backups/a.tar.gz", SizeBytes: 5}}, removed: 3}
	f := newBackupRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/backups", strings.NewReader(`{"no_upload":true}`)))
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"warnings":["warn"]`) {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/backups", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"size_bytes":5`) {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/backups/prune", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed":3`) {
		t.Fatalf("prune status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.createErr = errors.New("no data directory configured")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/backups", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "no data directory") {
		t.Fatalf("create failure status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.listErr = errors.New("db down")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/backups", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("list failure status=%d", rec.Code)
	}
	svc.pruneErr = errors.New("prune failed")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/backups/prune", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("prune failure status=%d", rec.Code)
	}
	f = newBackupRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/backups", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member status=%d", rec.Code)
	}
}

func TestBackupUIRoutes(t *testing.T) {
	svc := &fakeBackupService{backups: []repositories.Backup{{ID: 1, Path: "/tmp/a.tar.gz", SizeBytes: 2048}}}
	f := newBackupRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/backups", nil))
	if rec.Code != http.StatusOK || f.rendered["Backups"] == nil {
		t.Fatalf("ui list status=%d rendered=%+v", rec.Code, f.rendered)
	}
	f = newBackupRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/backups", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("member ui status=%d", rec.Code)
	}
	svc.createErr = errors.New("fail")
	f = newBackupRouterFixture(svc, true)
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/backups", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("ui create failure status=%d", rec.Code)
	}
	svc.createErr = nil
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/backups", nil))
	if rec.Code != http.StatusSeeOther || len(f.flash) == 0 {
		t.Fatalf("ui create status=%d flash=%+v", rec.Code, f.flash)
	}
}

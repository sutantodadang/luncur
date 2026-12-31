package routers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/audit/repositories"
	"github.com/sutantodadang/luncur/internal/audit/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeService struct {
	entries        []repositories.Entry
	listErr        error
	recorded       []services.Record
	recordedCtxErr error
	lastQuery      repositories.Query
}

func (f *fakeService) Record(ctx context.Context, rec services.Record) error {
	f.recordedCtxErr = ctx.Err()
	f.recorded = append(f.recorded, rec)
	return nil
}

func (f *fakeService) List(_ context.Context, q repositories.Query) ([]repositories.Entry, error) {
	f.lastQuery = q
	return f.entries, f.listErr
}

type routerFixture struct {
	mux       *http.ServeMux
	service   *fakeService
	rendered  map[string]any
	template  string
	queryUser string
}

func newRouterFixture(t *testing.T, service *fakeService, user store.User, admin bool) *routerFixture {
	t.Helper()
	f := &routerFixture{mux: http.NewServeMux(), service: service}
	adminOnly := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	uiPage := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	RegisterRoutes(f.mux, Dependencies{
		Service:   service,
		AdminOnly: adminOnly,
		UIPage:    uiPage,
		UIAdmin: func(w http.ResponseWriter, _ store.User) bool {
			if !admin {
				http.Error(w, "not found", http.StatusNotFound)
			}
			return admin
		},
		RenderPage: func(_ http.ResponseWriter, _ *http.Request, template string, data any) {
			f.template = template
			f.rendered, _ = data.(map[string]any)
		},
		CSRF: func(http.ResponseWriter, *http.Request) string { return "csrf" },
	})
	return f
}

func TestAuditAPIRouteSuccessAndFailure(t *testing.T) {
	svc := &fakeService{entries: []repositories.Entry{{ID: 7, CreatedAt: "2026-12-31 00:00:00", UserEmail: "a@b.co", Action: "POST /v1/projects", Target: "/v1/projects"}}}
	f := newRouterFixture(t, svc, store.User{Email: "a@b.co", Role: "admin"}, true)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/audit?limit=10&offset=5&user=a@b.co&contains=projects", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Entries []struct {
			ID        int64  `json:"id"`
			UserEmail string `json:"user_email"`
			Action    string `json:"action"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Entries) != 1 || body.Entries[0].ID != 7 || body.Entries[0].UserEmail != "a@b.co" {
		t.Fatalf("body = %+v", body)
	}
	if svc.lastQuery.Limit != 10 || svc.lastQuery.Offset != 5 || svc.lastQuery.User != "a@b.co" || svc.lastQuery.Contains != "projects" {
		t.Fatalf("query = %+v", svc.lastQuery)
	}
	// Empty result must be JSON [] not null.
	svc.entries = nil
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/audit", nil))
	if !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Fatalf("empty entries body=%s", rec.Body.String())
	}
	// Upstream failure returns the API error envelope.
	svc.listErr = errors.New("db down")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/audit", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"internal"`) {
		t.Fatalf("failure status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAuditUIRoutePaginationAndAdminGate(t *testing.T) {
	var entries []repositories.Entry
	for i := 0; i < 51; i++ {
		entries = append(entries, repositories.Entry{ID: int64(i + 1)})
	}
	svc := &fakeService{entries: entries}
	f := newRouterFixture(t, svc, store.User{Email: "a@b.co", Role: "admin"}, true)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/audit?page=2&user=u&contains=c", nil))
	if f.template != "audit.html" || f.rendered["HasNext"] != true || f.rendered["HasPrev"] != true || f.rendered["Page"] != 2 {
		t.Fatalf("template=%s data=%+v", f.template, f.rendered)
	}
	if got := f.rendered["Entries"].([]repositories.Entry); len(got) != 50 {
		t.Fatalf("entries len=%d", len(got))
	}
	if svc.lastQuery.Limit != 51 || svc.lastQuery.Offset != 100 || svc.lastQuery.User != "u" || svc.lastQuery.Contains != "c" {
		t.Fatalf("query=%+v", svc.lastQuery)
	}
	svc.listErr = errors.New("boom")
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/audit", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("list failure status=%d", rec.Code)
	}
	// Non-admin gate stays 404 before list.
	f = newRouterFixture(t, svc, store.User{Email: "m@b.co", Role: "member"}, false)
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/audit", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("member status=%d", rec.Code)
	}
}

func TestAuditMiddlewareRecordsMutationsOnly(t *testing.T) {
	svc := &fakeService{}
	handler := Middleware(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info := FromContext(r.Context()); info != nil {
			info.Email = "a@b.co"
			info.Pattern = r.Pattern
		}
		w.WriteHeader(http.StatusCreated)
	}))
	// Successful mutation records one row; canceled request context does not drop it.
	req := httptest.NewRequest(http.MethodPost, "/v1/invites/secret-token", nil)
	req.Pattern = "DELETE /v1/invites/{token}"
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	rc := httptest.NewRecorder()
	handler.ServeHTTP(rc, req.WithContext(ctx))
	if len(svc.recorded) != 1 || svc.recorded[0].Email != "a@b.co" || svc.recorded[0].Target != "DELETE /v1/invites/{token}" {
		t.Fatalf("recorded = %+v", svc.recorded)
	}
	if svc.recordedCtxErr != nil {
		t.Fatalf("record context canceled: %v", svc.recordedCtxErr)
	}
	// GET skips audit entirely.
	rc = httptest.NewRecorder()
	handler.ServeHTTP(rc, httptest.NewRequest(http.MethodGet, "/v1/audit", nil))
	if len(svc.recorded) != 1 {
		t.Fatalf("GET recorded audit: %+v", svc.recorded)
	}
	// Failed mutation skips audit.
	svc.recorded = nil
	handler = Middleware(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info := FromContext(r.Context()); info != nil {
			info.Email = "a@b.co"
			info.Pattern = r.Pattern
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	rc = httptest.NewRecorder()
	handler.ServeHTTP(rc, httptest.NewRequest(http.MethodPost, "/v1/projects", nil))
	if len(svc.recorded) != 0 {
		t.Fatalf("failed mutation recorded audit: %+v", svc.recorded)
	}
}

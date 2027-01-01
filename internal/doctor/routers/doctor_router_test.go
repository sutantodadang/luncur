package routers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sutantodadang/luncur/internal/doctor/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeDoctorService struct {
	checks []services.Check
}

func (f *fakeDoctorService) Run(context.Context) []services.Check { return f.checks }

func newDoctorRouterFixture(svc *fakeDoctorService, admin bool) (*http.ServeMux, *map[string]any) {
	rendered := map[string]any{}
	mux := http.NewServeMux()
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
	RegisterRoutes(mux, Dependencies{
		Service:   svc,
		Version:   "v1.2.3",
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
			if m, ok := data.(map[string]any); ok {
				for k, v := range m {
					rendered[k] = v
				}
			}
		},
		CSRF: func(http.ResponseWriter, *http.Request) string { return "csrf" },
	})
	return mux, &rendered
}

func TestDoctorAPIRoute(t *testing.T) {
	svc := &fakeDoctorService{checks: []services.Check{{Name: "database", Status: "ok", Detail: "reachable"}}}
	mux, _ := newDoctorRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/doctor", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	var out struct {
		Version string           `json:"server_version"`
		Checks  []services.Check `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Version != "v1.2.3" || len(out.Checks) != 1 || out.Checks[0].Name != "database" {
		t.Fatalf("out = %+v", out)
	}
	mux, _ = newDoctorRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/doctor", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member status=%d", rec.Code)
	}
}

func TestDoctorUIRoute(t *testing.T) {
	svc := &fakeDoctorService{checks: []services.Check{
		{Name: "database", Status: "ok", Detail: "reachable"},
		{Name: "backups", Status: "warn", Detail: "off"},
		{Name: "registry", Status: "fail", Detail: "down"},
	}}
	mux, rendered := newDoctorRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/doctor", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	rows, ok := (*rendered)["Checks"].([]uiDoctorRow)
	if !ok || len(rows) != 3 || rows[0].Chip != "chip-ok" || rows[1].Chip != "chip-warn" || rows[2].Chip != "chip-bad" {
		t.Fatalf("rows = %#v", (*rendered)["Checks"])
	}
	mux, _ = newDoctorRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/doctor", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("member ui status=%d", rec.Code)
	}
}

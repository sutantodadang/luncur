package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/appmetrics/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeMetricsService struct {
	metrics services.AppMetrics
	appErr  error
	scrape  string
	listErr error
}

func (f *fakeMetricsService) AppMetrics(context.Context, string, string, int64) (services.AppMetrics, error) {
	return f.metrics, f.appErr
}
func (f *fakeMetricsService) Scrape(context.Context) (string, error) { return f.scrape, f.listErr }

func newMetricsRouterFixture(svc *fakeMetricsService, token string, appOK bool) *http.ServeMux {
	mux := http.NewServeMux()
	user := store.User{ID: 1}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed: func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
		},
		ResolveApp: func(w http.ResponseWriter, _ *http.Request, _ store.User) (string, string, int64, bool) {
			if !appOK {
				http.Error(w, "not found", http.StatusNotFound)
				return "", "", 0, false
			}
			return "luncur-shop", "web", 2, true
		},
		Token: func(context.Context) (string, error) { return token, nil },
	})
	return mux
}

func TestAppMetricsAPIRouteSuccessAndFailure(t *testing.T) {
	svc := &fakeMetricsService{metrics: services.AppMetrics{Available: true, CPUMillicores: 5, DeployCount: 3}}
	mux := newMetricsRouterFixture(svc, "", true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/shop/apps/web/metrics", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cpu_millicores":5`) || !strings.Contains(rec.Body.String(), `"deploy_count":3`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.appErr = errors.New("db down")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/shop/apps/web/metrics", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("failure status=%d", rec.Code)
	}
	svc.appErr = nil
	mux = newMetricsRouterFixture(svc, "", false)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/shop/apps/web/metrics", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("denied status=%d", rec.Code)
	}
}

func TestPrometheusRouteTokenGates(t *testing.T) {
	svc := &fakeMetricsService{scrape: "# TYPE luncur_app_deploys_total counter\n"}
	mux := newMetricsRouterFixture(svc, "", true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics/prometheus", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unset token status=%d", rec.Code)
	}
	mux = newMetricsRouterFixture(svc, "s3cret", true)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics/prometheus", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/metrics/prometheus", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "luncur_app_deploys_total") {
		t.Fatalf("scrape status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.listErr = errors.New("db down")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("scrape failure status=%d", rec.Code)
	}
}

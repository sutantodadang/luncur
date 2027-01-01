package routers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/selfupdate/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeUpdateService struct {
	img string
	err error
}

func (f *fakeUpdateService) UpdateServerImage(context.Context, string, string) (string, error) {
	return f.img, f.err
}

func newUpdateRouterFixture(svc *fakeUpdateService, admin bool) *http.ServeMux {
	mux := http.NewServeMux()
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		AdminOnly: func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				if !admin {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
				next(w, r, store.User{ID: 1, Role: "admin"})
			}
		},
	})
	return mux
}

func TestSystemUpdateRoute(t *testing.T) {
	svc := &fakeUpdateService{img: "ghcr.io/sutantodadang/luncur:v9.9.9"}
	mux := newUpdateRouterFixture(svc, true)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/system/update", strings.NewReader(`{"version":"v9.9.9"}`)))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"image":"ghcr.io/sutantodadang/luncur:v9.9.9"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrInvalidRequest
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/system/update", strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid status=%d", rec.Code)
	}
	svc.err = services.ErrKubeUnavailable
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/system/update", strings.NewReader(`{}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no kube status=%d", rec.Code)
	}
	svc.err = errors.New("boom")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/system/update", strings.NewReader(`{}`)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("error status=%d", rec.Code)
	}
	mux = newUpdateRouterFixture(svc, false)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/system/update", strings.NewReader(`{}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member status=%d", rec.Code)
	}
}

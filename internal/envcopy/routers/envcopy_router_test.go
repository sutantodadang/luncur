package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/envcopy/repositories"
	"github.com/sutantodadang/luncur/internal/envcopy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeEnvCopyService struct {
	sum services.Summary
	err error
	got [2]string
}

func (f *fakeEnvCopyService) CopyByName(_ context.Context, _ int64, source, target string) (services.Summary, error) {
	f.got = [2]string{source, target}
	return f.sum, f.err
}
func (f *fakeEnvCopyService) CopyEnvs(context.Context, repositories.Environment, repositories.Environment) (services.Summary, error) {
	return f.sum, f.err
}

func newEnvCopyRouterFixture(svc *fakeEnvCopyService) (*http.ServeMux, *[]string) {
	mux := http.NewServeMux()
	flashes := []string{}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, store.User{ID: 1}) }
	}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  authed,
		UIPage:  authed,
		ResolveProjectWrite: func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool) {
			return repositories.Project{ID: 1, Name: "p"}, true
		},
		Flash: func(_ http.ResponseWriter, _, msg string) { flashes = append(flashes, msg) },
	})
	return mux, &flashes
}

func TestEnvCopyRoutes(t *testing.T) {
	svc := &fakeEnvCopyService{sum: services.Summary{AppsCreated: 1, Warnings: []string{"w"}}}
	mux, flashes := newEnvCopyRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/envs/copy", strings.NewReader(`{"source":"prod","target":"stg"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"apps_created":1`) || svc.got != [2]string{"prod", "stg"} {
		t.Fatalf("api status=%d body=%s got=%v", rec.Code, rec.Body.String(), svc.got)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/envs/copy", strings.NewReader(`{"source":"prod","target":"prod"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("same env status=%d", rec.Code)
	}
	svc.err = services.ErrTargetEnvNotFound
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/envs/copy", strings.NewReader(`{"source":"prod","target":"missing"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing target status=%d", rec.Code)
	}
	svc.err = nil
	req := httptest.NewRequest(http.MethodPost, "/ui/projects/p/envs/copy", strings.NewReader(url.Values{"from": {"prod"}, "to": {"stg"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(*flashes) != 1 || !strings.Contains((*flashes)[0], "warnings") {
		t.Fatalf("ui status=%d flashes=%v", rec.Code, *flashes)
	}
}

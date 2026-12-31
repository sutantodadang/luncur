package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/webhooks/repositories"
	"github.com/sutantodadang/luncur/internal/webhooks/services"
)

type fakeWebhookService struct {
	secret   string
	err      error
	out      services.TriggerResult
	disabled bool
	shown    bool
}

func (f *fakeWebhookService) Path(project, app string) string {
	return services.WebhookPath(project, app)
}
func (f *fakeWebhookService) Enable(context.Context, repositories.App) (string, error) {
	return f.secret, f.err
}
func (f *fakeWebhookService) Disable(context.Context, repositories.App) error {
	f.disabled = true
	return f.err
}
func (f *fakeWebhookService) Show(repositories.App) bool { return f.shown }
func (f *fakeWebhookService) Trigger(context.Context, string, string, string, http.Header, []byte) (services.TriggerResult, error) {
	return f.out, f.err
}
func (f *fakeWebhookService) Replay(context.Context, http.Header, string) bool { return false }

func newWebhookRouterFixture(svc *fakeWebhookService, app repositories.App, project repositories.Project) (*http.ServeMux, *[]string, *bool) {
	mux := http.NewServeMux()
	flashes := []string{}
	rendered := false
	user := store.User{ID: 1}
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, user) }
	}
	res := Resolved{Project: project, App: app}
	RegisterRoutes(mux, Dependencies{
		Service:      svc,
		Authed:       authed,
		UIPage:       authed,
		ResolveWrite: func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool) { return res, true },
		ResolveRead:  func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool) { return res, true },
		ResolveUI:    func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool) { return res, true },
		RenderEnable: func(http.ResponseWriter, *http.Request, store.User, repositories.Project, repositories.App, string) {
			rendered = true
		},
		RedirectDisable: func(w http.ResponseWriter, _ *http.Request, _ repositories.Project, _ repositories.App) {
			w.WriteHeader(http.StatusSeeOther)
		},
		Flash: func(_ http.ResponseWriter, _, msg string) { flashes = append(flashes, msg) },
	})
	return mux, &flashes, &rendered
}

func TestWebhookManageRoutes(t *testing.T) {
	svc := &fakeWebhookService{secret: "abcd", shown: true}
	app := repositories.App{ID: 1, Name: "a", SourceType: "git", WebhookSecret: []byte("x")}
	mux, _, _ := newWebhookRouterFixture(svc, app, repositories.Project{ID: 1, Name: "p"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/webhook", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"secret":"abcd"`) || !strings.Contains(rec.Body.String(), `"path":"/hooks/apps/p/a"`) {
		t.Fatalf("enable status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/apps/a/webhook", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Fatalf("show status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/projects/p/apps/a/webhook", nil))
	if rec.Code != http.StatusOK || !svc.disabled {
		t.Fatalf("disable status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrNotGitApp
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/webhook", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-git status=%d", rec.Code)
	}
	svc.err = services.ErrSealerUnavailable
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/projects/p/apps/a/webhook", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("sealer status=%d", rec.Code)
	}
}

func TestWebhookTriggerAndUIRoutes(t *testing.T) {
	svc := &fakeWebhookService{out: services.TriggerResult{Kind: "deployment", DeploymentID: "d1"}}
	app := repositories.App{ID: 1, Name: "a", SourceType: "git", WebhookSecret: []byte("x")}
	mux, flashes, rendered := newWebhookRouterFixture(svc, app, repositories.Project{ID: 1, Name: "p"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/hooks/apps/p/a", strings.NewReader(`{}`)))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"deployment_id":"d1"`) {
		t.Fatalf("trigger status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.out = services.TriggerResult{Kind: "duplicate"}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/hooks/apps/p/a", strings.NewReader(`{}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"duplicate":true`) {
		t.Fatalf("duplicate status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = services.ErrUnauthorized
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/hooks/apps/p/a", strings.NewReader(`{}`)))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "unauthorized") {
		t.Fatalf("unauthorized status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc.err = nil
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/projects/p/apps/a/webhook", nil))
	if rec.Code != http.StatusOK || !*rendered {
		t.Fatalf("ui enable status=%d rendered=%v", rec.Code, *rendered)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ui/projects/p/apps/a/webhook/disable", nil))
	if rec.Code != http.StatusSeeOther || len(*flashes) == 0 {
		t.Fatalf("ui disable status=%d flashes=%v", rec.Code, *flashes)
	}
}

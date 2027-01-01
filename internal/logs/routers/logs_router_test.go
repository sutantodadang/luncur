package routers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/logs/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeLogsService struct {
	pods  []string
	err   error
	lines []string
}

func (f *fakeLogsService) Pods(context.Context, string, string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.pods, nil
}
func (f *fakeLogsService) Stream(_ context.Context, _ string, _ []string, _ bool, _, _ int64, emit func(string)) error {
	for _, l := range f.lines {
		emit(l)
	}
	return nil
}

type plainFlusher struct{ http.ResponseWriter }

func (plainFlusher) Flush() {}

func newLogsRouterFixture(svc *fakeLogsService) (*http.ServeMux, *[]string, *bool) {
	mux := http.NewServeMux()
	ended := []string{}
	started := false
	authed := func(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { next(w, r, store.User{ID: 1}) }
	}
	RegisterRoutes(mux, Dependencies{
		Service: svc,
		Authed:  authed,
		Resolve: func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool) {
			return Resolved{Namespace: "ns", Selector: "app.kubernetes.io/name=a"}, true
		},
		CheckKube: func(http.ResponseWriter) bool { return true },
		SSEStart: func(w http.ResponseWriter) (http.Flusher, bool) {
			started = true
			return plainFlusher{w}, true
		},
		SSEData: func(w http.ResponseWriter, _ http.Flusher, line string) { w.Write([]byte("data:" + line + "\n")) },
		SSEEnd:  func(_ http.ResponseWriter, _ http.Flusher, msg string) { ended = append(ended, msg) },
	})
	return mux, &ended, &started
}

func TestLogsRoute(t *testing.T) {
	svc := &fakeLogsService{pods: []string{"p1"}, lines: []string{"hello"}}
	mux, ended, started := newLogsRouterFixture(svc)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/apps/a/logs?tail=5", nil))
	if rec.Code != http.StatusOK || !*started || len(*ended) != 1 || (*ended)[0] != "eof" || !strings.Contains(rec.Body.String(), "data:hello") {
		t.Fatalf("status=%d started=%v ended=%v body=%s", rec.Code, *started, *ended, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/apps/a/logs?tail=bad", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad tail status=%d", rec.Code)
	}
	svc.err = services.ErrNoPods
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/p/apps/a/logs", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no_pods") {
		t.Fatalf("no pods status=%d body=%s", rec.Code, rec.Body.String())
	}
}

package routers

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	uiliveservices "github.com/sutantodadang/luncur/internal/uilive/services"
)

type fakeService struct {
	body []byte
	err  error
	page string
}

func (f *fakeService) IsLiveRequest(r *http.Request) bool     { return false }
func (f *fakeService) Regions(page string, data any) []string { return nil }
func (f *fakeService) Render(tmpl uiliveservices.Template, page string, data any) ([]byte, error) {
	f.page = page
	return f.body, f.err
}

func TestRenderLiveWritesSnapshotHeadersAndBody(t *testing.T) {
	svc := &fakeService{body: []byte(`<div data-live="workspace-tree"></div>`)}
	rt := NewRouter(Dependencies{Service: svc})
	rec := httptest.NewRecorder()
	rt.RenderLive(rec, "projects.html", map[string]any{"X": 1})

	resp := rec.Result()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := resp.Header.Get("X-Luncur-Live"); got != "1" {
		t.Fatalf("X-Luncur-Live = %q", got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != string(svc.body) {
		t.Fatalf("body = %q, want %q", body, svc.body)
	}
	if svc.page != "projects.html" {
		t.Fatalf("page = %q", svc.page)
	}
}

func TestRenderLiveErrorReturns500WithoutSnapshotHeaders(t *testing.T) {
	svc := &fakeService{err: errors.New("render live x: boom")}
	rt := NewRouter(Dependencies{Service: svc})
	rec := httptest.NewRecorder()
	rt.RenderLive(rec, "projects.html", nil)

	resp := rec.Result()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Luncur-Live") != "" || resp.Header.Get("Cache-Control") != "" {
		t.Fatalf("unexpected live headers: %v", resp.Header)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "internal error\n" {
		t.Fatalf("body = %q", body)
	}
}

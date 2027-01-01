package services

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestIsLiveRequest(t *testing.T) {
	svc := NewService()
	cases := []struct {
		method string
		header string
		want   bool
	}{
		{http.MethodGet, "1", true},
		{http.MethodGet, "", false},
		{http.MethodGet, "0", false},
		{http.MethodPost, "1", false},
		{http.MethodHead, "1", false},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(tc.method, "/ui/", nil)
		if tc.header != "" {
			r.Header.Set(LiveHeader, tc.header)
		}
		if got := svc.IsLiveRequest(r); got != tc.want {
			t.Fatalf("IsLiveRequest(%s, %q) = %v, want %v", tc.method, tc.header, got, tc.want)
		}
	}
}

func TestRegions(t *testing.T) {
	svc := NewService()
	cases := []struct {
		page string
		data any
		want []string
	}{
		{"unknown.html", nil, []string{"workspace-tree"}},
		{"projects.html", nil, []string{"workspace-tree", "projects-live"}},
		{"apps.html", nil, []string{"workspace-tree", "apps-live", "project-addons-live", "project-pipelines-live"}},
		{"nodes.html", nil, []string{"workspace-tree", "nodes-live", "gpu-instances-live"}},
		{"pipeline.html", nil, []string{"workspace-tree", "pipeline-runs-live"}},
		{"app.html", map[string]any{"Tab": "overview"}, []string{"workspace-tree", "app-address", "app-state", "overview-live"}},
		{"app.html", map[string]any{"Tab": "ship"}, []string{"workspace-tree", "app-address", "app-state", "rollout-live", "deploy-history-live"}},
		{"app.html", map[string]any{"Tab": "observe"}, []string{"workspace-tree", "app-address", "app-state", "log-source-live", "pods-live"}},
		{"app.html", map[string]any{"Tab": "wire"}, []string{"workspace-tree", "app-address", "app-state", "domains-live"}},
		{"app.html", map[string]any{"Tab": "data"}, []string{"workspace-tree", "app-address", "app-state", "volumes-live", "app-addons-live"}},
		{"app.html", map[string]any{"Tab": "jobs"}, []string{"workspace-tree", "app-address", "app-state", "runs-live", "sweeps-live", "cron-runs-live"}},
		{"app.html", map[string]any{"Tab": "bogus"}, []string{"workspace-tree", "app-address", "app-state"}},
		{"app.html", nil, []string{"workspace-tree", "app-address", "app-state"}},
	}
	for _, tc := range cases {
		if got := svc.Regions(tc.page, tc.data); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("Regions(%q, %v) = %v, want %v", tc.page, tc.data, got, tc.want)
		}
	}
}

type fakeTemplate struct {
	names []string
	fail  string
}

func (f *fakeTemplate) ExecuteTemplate(w io.Writer, name string, data any) error {
	f.names = append(f.names, name)
	if name == f.fail {
		return errors.New("boom")
	}
	_, err := io.WriteString(w, "<"+name+">")
	return err
}

func TestRender(t *testing.T) {
	svc := NewService()
	tmpl := &fakeTemplate{}
	data := map[string]any{"Tab": "wire"}
	body, err := svc.Render(tmpl, "app.html", data)
	if err != nil {
		t.Fatal(err)
	}
	want := "<workspace-tree><app-address><app-state><domains-live>"
	if string(body) != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
	wantNames := []string{"workspace-tree", "app-address", "app-state", "domains-live"}
	if !reflect.DeepEqual(tmpl.names, wantNames) {
		t.Fatalf("names = %v, want %v", tmpl.names, wantNames)
	}
}

func TestRenderErrorNamesRegionAndDiscardsBuffer(t *testing.T) {
	svc := NewService()
	tmpl := &fakeTemplate{fail: "app-state"}
	body, err := svc.Render(tmpl, "app.html", map[string]any{"Tab": "overview"})
	if err == nil || !strings.Contains(err.Error(), "render live app-state") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if body != nil {
		t.Fatalf("body on error = %q, want nil", body)
	}
}

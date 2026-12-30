package nativedashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestNativeDashboardBrowser(t *testing.T) {
	if os.Getenv("LUNCUR_BROWSER_TEST") != "1" {
		t.Skip("set LUNCUR_BROWSER_TEST=1 with Python Playwright and Chromium")
	}
	h := newHub([]source{{Kind: applications, Namespace: "apps"}, {Kind: builds, Namespace: "builds"}, {Kind: deployments, Namespace: "apps"}, {Kind: releases, Namespace: "apps"}}, 8)
	for _, kind := range []string{applications, builds, deployments, releases} {
		h.updateSource(kind, boolPtr(true), boolPtr(true), boolPtr(false))
	}
	for n := 0; n < 67; n++ {
		name := fmt.Sprintf("fixture-%03d", n)
		h.upsert(row{Key: "applications/apps/" + name, Kind: applications, Namespace: "apps", Name: name, UID: name, Phase: "Progressing", Image: "registry.example.com/long-repository-name/very-long-application@sha256:" + strings.Repeat("a", 64), ReplicasKnown: true, Desired: 2, Available: 1})
	}
	h.upsert(row{Key: "builds/builds/demo", Kind: builds, Namespace: "builds", Name: "demo", UID: "build-uid", Phase: "Running", Revision: strings.Repeat("b", 40)})
	d := &Dashboard{hub: h}
	handler := d.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Test fixtures only; these endpoints do not exist in production.
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/__test/") {
			switch r.URL.Path {
			case "/__test/update":
				h.upsert(row{Key: "applications/apps/fixture-030", Kind: applications, Namespace: "apps", Name: "fixture-030", UID: "fixture-030", Phase: "Ready", Image: "registry.example.com/long-repository-name/very-long-application@sha256:" + strings.Repeat("a", 64), ReplicasKnown: true, Desired: 2, Available: 2})
			case "/__test/reconnect":
				h.mu.Lock()
				for sub, active := range h.clients {
					if active {
						close(sub.done)
						h.clients[sub] = false
					}
				}
				h.mu.Unlock()
				h.upsert(row{Key: "applications/apps/fixture-030", Kind: applications, Namespace: "apps", Name: "fixture-030", UID: "fixture-030", Phase: "Suspended", Image: "registry.example.com/long-repository-name/very-long-application@sha256:" + strings.Repeat("a", 64), ReplicasKnown: true})
			case "/__test/source-down":
				h.updateSource(applications, nil, boolPtr(false), boolPtr(true))
			default:
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	defer h.close()
	cmd := exec.CommandContext(t.Context(), "python3", "testdata/dashboard_browser.py", srv.URL)
	result, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Chromium regression: %v\n%s", err, result)
	}
	t.Logf("%s", result)
}

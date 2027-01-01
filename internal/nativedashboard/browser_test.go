package nativedashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"

	"testing"
)

func TestNativeDashboardBrowser(t *testing.T) {
	if os.Getenv("LUNCUR_BROWSER_TEST") != "1" {
		t.Skip("set LUNCUR_BROWSER_TEST=1 with Python Playwright and Chromium")
	}
	h := newHub([]source{{Kind: applications, Namespace: "apps"}, {Kind: builds, Namespace: "builds"}, {Kind: deployments, Namespace: "apps"}, {Kind: releases, Namespace: "apps"}, {Kind: cronjobs, Namespace: "apps"}, {Kind: jobs, Namespace: "apps"}}, 8)
	for _, kind := range []string{applications, builds, deployments, releases, cronjobs, jobs} {
		h.updateSource(kind, boolPtr(true), boolPtr(true), boolPtr(false))
	}
	for n := 0; n < 67; n++ {
		name := fmt.Sprintf("fixture-%03d", n)
		h.upsert(row{Key: "applications/apps/" + name, Kind: applications, Namespace: "apps", Name: name, UID: name, Phase: "Progressing", Image: "registry.example.com/long-repository-name/very-long-application@sha256:" + strings.Repeat("a", 64), ReplicasKnown: true, Desired: 2, Available: 1})
	}
	h.upsert(row{Key: "builds/builds/demo", Kind: builds, Namespace: "builds", Name: "demo", UID: "build-uid", Phase: "Running", Revision: strings.Repeat("b", 40)})
	h.upsert(row{Key: "cronjobs/apps/native-daily", Kind: cronjobs, Namespace: "apps", Name: "native-daily", UID: "cron-uid", Phase: "Ready", Owner: "daily", Revision: "0 1 * * *"})
	h.upsert(row{Key: "jobs/apps/manual-import", Kind: jobs, Namespace: "apps", Name: "manual-import", UID: "job-uid", Phase: "Running", Release: "v1", ReplicasKnown: true, Desired: 1})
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
			case "/__test/job-done":
				h.upsert(row{Key: "jobs/apps/manual-import", Kind: jobs, Namespace: "apps", Name: "manual-import", UID: "job-uid", Phase: "Succeeded", Release: "v1", ReplicasKnown: true, Desired: 1, Available: 1})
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
	team := browserTeamFixture(t)
	cmd := exec.CommandContext(t.Context(), "python3", "testdata/dashboard_browser.py", srv.URL, team.URL)
	result, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Chromium regression: %v\n%s", err, result)
	}
	t.Logf("%s", result)
}

func browserTeamFixture(t *testing.T) *httptest.Server {
	t.Helper()
	var revoked atomic.Bool
	d := testTeamDashboard()
	for _, r := range d.scope {
		d.hub.updateSource(r.source.Kind, boolPtr(true), boolPtr(true), boolPtr(false))
	}
	f := newMutationFixture()
	f.changed = func(app map[string]any) {
		spec := app["spec"].(map[string]any)
		n, ok := spec["replicas"].(float64)
		if !ok {
			n = 1
		}
		img, _ := spec["image"].(string)
		// Simulate an authoritative watch status delta after the fixture API
		// accepts the patch. The real controller + Watch run in Kind CI.
		d.hub.upsert(row{Key: "applications/apps/private", Kind: applications, Namespace: "apps", Name: "private", UID: "uid", Phase: "Ready",
			Image: img, ReplicasKnown: true, Desired: int64(n), Available: int64(n)})
	}
	f.changed(f.app)
	d.hub.upsert(row{Key: "releases/apps/v1", Kind: releases, Namespace: "apps", Name: "v1", UID: "release-uid", Phase: "Recorded",
		Image: "registry.example.com/app@sha256:" + strings.Repeat("a", 64)})
	fake := f.handler(t)
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if revoked.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fake.ServeHTTP(w, r)
	}))
	srv := httptest.NewUnstartedServer(nil)
	handler, err := d.TeamMutationHandler("https://"+srv.Listener.Addr().String(), testConfig(api))
	if err != nil {
		_ = srv.Listener.Close()
		api.Close()
		t.Fatal(err)
	}
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/__test/external-change" {
			f.mu.Lock()
			f.version++
			f.app["metadata"].(map[string]any)["resourceVersion"] = fmt.Sprint(f.version)
			f.app["spec"].(map[string]any)["image"] = "registry.example.com/app:external"
			f.changed(f.app)
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/__test/revoke" {
			revoked.Store(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// The test fixture simulates the gateway injecting the user's ID token.
		r.Header.Set("Authorization", "Bearer browser-user")
		handler.ServeHTTP(w, r)
	})
	srv.StartTLS()
	t.Cleanup(func() { d.hub.close(); srv.Close(); api.Close() })
	return srv
}

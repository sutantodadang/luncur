package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func getLiveSnapshot(t *testing.T, base, path string, ck *http.Cookie) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Luncur-Live", "1")
	if ck != nil {
		req.AddCookie(ck)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func TestUILiveSnapshotTransitions(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "live@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"web","port":8080}`).Body.Close()
	u, err := st.GetUserByEmail("live@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	id := appID(t, st, "proj", "web")
	path := "/ui/projects/proj/apps/web"
	for _, status := range []string{"live", "building", "deploying", "failed", "live"} {
		if _, err := st.CreateDeployment(id, status, "nginx:1", 0); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ path, region string }{
			{path, "overview-live"},
			{path + "?tab=ship", "deploy-history-live"},
			{"/ui/projects/proj", "apps-live"},
			{"/ui/", "projects-live"},
			{"/ui/projects/proj/envs/production/apps/web", "app-state"},
		} {
			resp, body := getLiveSnapshot(t, srv.URL, tc.path, ck)
			if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Luncur-Live") != "1" || resp.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("%s invalid snapshot: %d %v", tc.path, resp.StatusCode, resp.Header)
			}
			want := status
			if tc.region == "projects-live" && status == "deploying" {
				want = "building"
			}
			if !strings.Contains(body, `data-live="`+tc.region+`"`) || !strings.Contains(body, want) || !strings.Contains(body, `data-live="workspace-tree"`) || strings.Contains(body, "<aside") || strings.Contains(body, "<html") {
				t.Fatalf("%s status %s invalid fragments: %s", tc.path, status, body)
			}
		}
	}
}

func TestUILiveSnapshotAuthAndSecretRedaction(t *testing.T) {
	t.Parallel()
	srv, st, _ := kubeServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	seedWebAPI(t, srv, admin)
	resp := doAuthed(t, "PUT", srv.URL+"/v1/projects/web/apps/api/env", admin, `{"key":"PRIVATE","value":"do-not-poll-this-secret"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("put env: %d", resp.StatusCode)
	}
	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	path := "/ui/projects/web/apps/api?tab=wire"
	status, normal := getUIPage(t, noRedirectClient(), srv.URL, path, ck)
	if status != http.StatusOK || !strings.Contains(normal, "do-not-poll-this-secret") {
		t.Fatalf("normal wire page missing test secret: %d", status)
	}
	live, body := getLiveSnapshot(t, srv.URL, path, ck)
	if live.StatusCode != http.StatusOK || !strings.Contains(body, `data-live="domains-live"`) || strings.Contains(body, "do-not-poll-this-secret") || strings.Contains(body, "env-secret-") {
		t.Fatalf("live snapshot status=%d leaked or missing domains", live.StatusCode)
	}
	member, err := st.CreateUser("other@b.co", "pw123456", "member")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cookie *http.Cookie
		status int
	}{
		{nil, http.StatusSeeOther},
		{uiSessionCookie(t, st, member.ID), http.StatusNotFound},
	} {
		resp, _ := getLiveSnapshot(t, srv.URL, path, tc.cookie)
		if resp.StatusCode != tc.status || resp.Header.Get("X-Luncur-Live") != "" {
			t.Fatalf("unauthorized snapshot: %d, want %d", resp.StatusCode, tc.status)
		}
	}
}

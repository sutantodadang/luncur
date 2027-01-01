package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/nativemigration"
)

func TestUINativeMigrationReadOnlyAdmin(t *testing.T) {
	t.Parallel()
	srv, st := settingsTestServer(t)
	admin, err := st.CreateUser("native-admin@example.com", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.CreateUser("native-member@example.com", "password123", "member")
	if err != nil {
		t.Fatal(err)
	}
	project, err := st.CreateProject("migration-fixture")
	if err != nil {
		t.Fatal(err)
	}
	app, err := st.CreateApp(project.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetEnv(app.ID, "PRIVATE_ENV_KEY", []byte("PRIVATE_ENV_VALUE")); err != nil {
		t.Fatal(err)
	}
	client := noRedirectClient()
	adminCookie := uiSessionCookie(t, st, admin.ID)
	memberCookie := uiSessionCookie(t, st, member.ID)
	const path = "/ui/settings/native-migration"
	for _, endpoint := range []string{path, path + "?format=json"} {
		status, _ := getUIPage(t, client, srv.URL, endpoint, memberCookie)
		if status != http.StatusNotFound {
			t.Fatalf("member %s: %d", endpoint, status)
		}
	}
	status, settings := getUIPage(t, client, srv.URL, "/ui/settings", adminCookie)
	if status != http.StatusOK || !strings.Contains(settings, path) {
		t.Fatal("settings missing migration link")
	}
	status, body := getUIPage(t, client, srv.URL, path, adminCookie)
	if status != http.StatusOK || !strings.Contains(body, "migration-fixture") || !strings.Contains(body, "migration not authorized") {
		t.Fatalf("migration page: %d %s", status, body)
	}
	if strings.Contains(body, "PRIVATE_ENV_") {
		t.Fatal("migration page exposed environment data")
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL+path+"?format=json", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(adminCookie)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("inventory download: %d %v", resp.StatusCode, resp.Header)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil || strings.Contains(string(raw), "PRIVATE_ENV_") {
		t.Fatal("inventory download exposed environment data or could not be read")
	}
	var report nativemigration.LegacyInventory
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Applications) != 1 || report.Applications[0].Name != "web" || report.Applications[0].EnvironmentVariables != 1 || len(report.Deployments) != 0 {
		t.Fatalf("unexpected inventory: %+v", report)
	}
	// The inventory has no mutation endpoint.
	req, err = http.NewRequest(http.MethodPost, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(adminCookie)
	post, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	post.Body.Close()
	if post.StatusCode != http.StatusMethodNotAllowed && post.StatusCode != http.StatusNotFound {
		t.Fatalf("migration mutation endpoint unexpectedly exists: %d", post.StatusCode)
	}
}

package nativemigration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/store"
)

func legacyBackupFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "legacy backup.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	p, err := st.CreateProject("acme")
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.CreateEnvironment(p.ID, "preview", "preview", "main")
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateAppInEnv(e.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateApp(p.ID, "undeployed", 0, "worker", ""); err != nil {
		t.Fatal(err)
	}
	if err = st.SetEnv(a.ID, "SECRET_KEY_NAME", []byte("DO-NOT-EXPORT-ENV")); err != nil {
		t.Fatal(err)
	}
	if _, err = st.DB().Exec(`UPDATE apps SET git_url=?,git_token_enc=?,webhook_secret=?,replicas=3,cpu_milli=250,autoscale_min=2,autoscale_max=5,autoscale_cpu=70,health_path='/DO-NOT-EXPORT-HEALTH',suspended=1 WHERE id=?`, "https://private.example.com/DO-NOT-EXPORT-GIT", []byte("DO-NOT-EXPORT-TOKEN"), []byte("DO-NOT-EXPORT-WEBHOOK"), a.ID); err != nil {
		t.Fatal(err)
	}
	d, err := st.CreateDeployment(a.ID, "live", "registry.example.com/DO-NOT-EXPORT-IMAGE@sha256:"+strings.Repeat("a", 64), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetDeploymentLog(d.ID, "/private/DO-NOT-EXPORT-LOG"); err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateDeployment(a.ID, "failed", "registry.example.com/DO-NOT-EXPORT-TAG:latest", 0); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadLegacyInventoryReadOnlyAndRedacted(t *testing.T) {
	path := legacyBackupFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	report, err := ReadLegacyInventory(context.Background(), path, 100, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Projects) != 1 || len(report.Environments) != 1 || len(report.Applications) != 2 || len(report.Deployments) != 2 {
		t.Fatalf("unexpected metadata inventory: %+v", report)
	}
	app := report.Applications[0]
	if app.Name != "web" || app.Namespace != "luncur-acme-preview" || app.EnvironmentVariables != 1 || app.LatestStatus != "failed" || app.DeploymentCount != 2 || !app.Webhook || app.Port != 8080 || app.Replicas != 3 || app.CPUMilli != 250 || app.AutoscaleMin != 2 || app.AutoscaleMax != 5 || app.AutoscaleCPU != 70 || !app.HealthConfigured || !app.Suspended || len(app.Review) == 0 {
		t.Fatalf("application review lost metadata: %+v", app)
	}
	if report.Applications[1].Namespace != "luncur-acme" || report.Applications[1].LatestStatus != "" || len(report.Applications[1].Review) == 0 {
		t.Fatal("unreleased legacy app was omitted")
	}
	if report.Deployments[0].Digest != "sha256:"+strings.Repeat("a", 64) || report.Deployments[1].Digest != "" {
		t.Fatal("history digest incorrect")
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "DO-NOT-EXPORT") || strings.Contains(string(data), "SECRET_KEY_NAME") {
		t.Fatal("report leaked raw private configuration or log metadata")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("inventory modified source backup")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
			t.Fatal("inventory created a sidecar")
		}
	}
	if limited, err := ReadLegacyInventory(context.Background(), path, 1, false); err == nil || limited.Version != 0 {
		t.Fatal("oversized inventory was silently truncated")
	}
	noHistory, err := ReadLegacyInventory(context.Background(), path, 100, false)
	if err != nil || len(noHistory.Deployments) != 0 || noHistory.History.Deployments != 2 {
		t.Fatal("history must be explicitly included")
	}
}

func TestReadLegacyInventoryRefusesUnsafeSource(t *testing.T) {
	ctx := context.Background()
	path := legacyBackupFixture(t)
	if _, err := ReadLegacyInventory(ctx, path+".missing", 100, false); err == nil {
		t.Fatal("missing file accepted")
	}
	if err := os.WriteFile(path+"-wal", []byte("sidecar"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLegacyInventory(ctx, path, 100, false); err == nil {
		t.Fatal("WAL file accepted")
	}
}

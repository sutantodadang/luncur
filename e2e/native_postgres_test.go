//go:build e2e

package e2e

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/nativepostgres"
	"k8s.io/apimachinery/pkg/util/uuid"
)

// Validate generated fields using the actual pinned upstream CNPG schemas in
// Kind. The database operator and Barman plugin are not installed by this test;
// successful admission is not a successful database/backup/restore.
func TestNativePostgresSchema(t *testing.T) {
	if os.Getenv("LUNCUR_CNPG_SCHEMA_TEST") != "1" {
		t.Skip("CNPG schema fixture not installed")
	}
	cfg := os.Getenv("KUBECONFIG")
	if cfg == "" {
		t.Fatal("KUBECONFIG is required for CNPG schema test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	run := func(ctx context.Context, input string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "kubectl", append([]string{"--kubeconfig", cfg}, args...)...)
		cmd.Stdin = strings.NewReader(input)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("kubectl %v: %v: %s", args, err, out)
		}
	}
	ns := "cnpg-schema-" + string(uuid.NewUUID())[:8]
	run(ctx, "", "create", "namespace", ns)
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		run(c, "", "delete", "namespace", ns, "--wait=false")
	})
	c := nativepostgres.DefaultConfig()
	c.Namespace, c.Name, c.Image, c.StorageClass = ns, "orders", "registry.example.com/postgres:18.1@sha256:"+strings.Repeat("a", 64), "fixture-storage"
	check := func(c nativepostgres.Config) {
		t.Helper()
		raw, err := nativepostgres.Render(c)
		if err != nil {
			t.Fatal(err)
		}
		run(ctx, string(raw), "create", "--dry-run=server", "--validate=strict", "-f", "-")
	}
	check(c)
	c.Instances, c.Synchronous, c.BackupStore = 3, true, "orders-archive"
	check(c)
	c.Name, c.RestoreStore, c.RestoreServer, c.RestoreTime, c.BackupStore = "orders-restored", "source-archive", "orders", "2026-12-01T00:00:00Z", "recovery-archive"
	check(c)
	backup, err := nativepostgres.Backup(ns, "orders-manual", "orders")
	if err != nil {
		t.Fatal(err)
	}
	run(ctx, string(backup), "create", "--dry-run=server", "--validate=strict", "-f", "-")
}

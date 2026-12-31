package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestNativePostgresCommand(t *testing.T) {
	cmd := nativePostgresCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"render", "orders", "-n", "prod-db", "--image", "registry.example.com/postgres:18.1@sha256:" + strings.Repeat("a", 64), "--storage-class", "fast", "--backup-store", "orders-archive"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "kind: Cluster") || !strings.Contains(out.String(), "kind: ScheduledBackup") {
		t.Fatal("missing manifests")
	}
}

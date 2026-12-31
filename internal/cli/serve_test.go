package cli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/store"
)

func TestBootstrapAdmin(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")

	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := bootstrapAdmin(st, "root@b.co:hunter2222"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, err := st.Authenticate("root@b.co", "hunter2222"); err != nil {
		t.Fatalf("admin cannot authenticate: %v", err)
	}
	// Second call is a no-op, not an error (idempotent restarts).
	if err := bootstrapAdmin(st, "other@b.co:whatever123"); err != nil {
		t.Fatalf("second bootstrap: %v", err)
	}
	if _, err := st.Authenticate("other@b.co", "whatever123"); err == nil {
		t.Fatal("second admin should not have been created")
	}
	st.Close()
}

func TestRunStartupKubeOperationBoundsBlockedCall(t *testing.T) {
	elapsed, err := runStartupKubeOperation(10*time.Millisecond, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("startup Kube operation error = %v, want deadline exceeded", err)
	}
	if elapsed < 10*time.Millisecond || elapsed > time.Second {
		t.Fatalf("startup Kube operation elapsed %s, want bounded near 10ms", elapsed)
	}
}

func TestBootstrapAdminRejectsBadSpec(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := bootstrapAdmin(st, "no-colon-here"); err == nil {
		t.Fatal("want error for spec without colon")
	}
}

func TestServeSSHFlags(t *testing.T) {
	cmd := serveCmd()
	sshListen, err := cmd.Flags().GetString("ssh-listen")
	if err != nil || sshListen != ":2222" {
		t.Fatalf("ssh-listen default = %q err=%v, want :2222", sshListen, err)
	}
	if _, err := cmd.Flags().GetString("ssh-hostkey-file"); err != nil {
		t.Fatalf("ssh-hostkey-file flag missing: %v", err)
	}
}

func TestServeCertFlags(t *testing.T) {
	cmd := serveCmd()
	certProvider, err := cmd.Flags().GetString("cert-provider")
	if err != nil || certProvider != "" {
		t.Fatalf("cert-provider default = %q err=%v, want \"\"", certProvider, err)
	}
	if _, err := cmd.Flags().GetString("acme-email"); err != nil {
		t.Fatalf("acme-email flag missing: %v", err)
	}
}

func TestServeAuditExportFlagValidatesURL(t *testing.T) {
	cmd := serveCmd()
	if v, err := cmd.Flags().GetString("audit-export-url"); err != nil || v != "" {
		t.Fatalf("audit-export-url default = %q err=%v", v, err)
	}
	cmd.SetArgs([]string{"--audit-export-url=ftp://collector.invalid/audit"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "audit export URL") {
		t.Fatalf("invalid audit export URL error = %v", err)
	}
}

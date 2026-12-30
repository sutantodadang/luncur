package cli

import (
	"strings"
	"testing"
)

func TestNativeReleaseRequiresExplicitNamespace(t *testing.T) {
	cmd := nativeReleaseCmd()
	cmd.SetArgs([]string{"promote", "web", "version-a"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "namespace") {
		t.Fatalf("expected namespace validation before Kubernetes access, got %v", err)
	}
}

func TestNativeReleaseExportRequiresUniqueClusterID(t *testing.T) {
	cmd := nativeReleaseCmd()
	cmd.SetArgs([]string{"export", "version-a", "--namespace", "apps"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "cluster-id") {
		t.Fatalf("expected cluster ID validation before Kubernetes access, got %v", err)
	}
}

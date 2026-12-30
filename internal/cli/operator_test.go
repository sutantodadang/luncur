package cli

import (
	"strings"
	"testing"
)

func TestOperatorRequiresNamespace(t *testing.T) {
	cmd := operatorCmd()
	cmd.SetArgs(nil)
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "namespace") {
		t.Fatalf("expected namespace validation before contacting cluster, got %v", err)
	}
}

func TestOperatorBoundsWorkers(t *testing.T) {
	cmd := operatorCmd()
	cmd.SetArgs([]string{"--namespace", "apps", "--workers", "0"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "workers") {
		t.Fatalf("expected worker validation, got %v", err)
	}
}

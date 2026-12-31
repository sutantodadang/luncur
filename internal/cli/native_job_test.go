package cli

import (
	"strings"
	"testing"
)

func TestNativeJobRequiresExplicitContextAndIdentity(t *testing.T) {
	cmd := nativeJobCmd()
	cmd.SetArgs([]string{"run", "v1", "--name", "my-run", "--namespace", "demo", "--release-uid", "uid", "--apply"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "explicit --context") {
		t.Fatalf("job accepted implicit cluster selection: %v", err)
	}
}

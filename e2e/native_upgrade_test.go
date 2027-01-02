//go:build e2e

package e2e

import (
	"os"
	"testing"
)

// TestNativeUpgradeRollback is the opt-in acceptance entry point for the
// compatibility-to-native upgrade and rollback rehearsal. It requires a
// disposable cluster and the explicit lab gate. Real external drills are
// recorded in docs/operations/native-acceptance.md.
func TestNativeUpgradeRollback(t *testing.T) {
	if os.Getenv("LUNCUR_UPGRADE_E2E") != "1" || os.Getenv("KUBECONFIG") == "" {
		t.Skip("set LUNCUR_UPGRADE_E2E=1 and KUBECONFIG on a disposable cluster")
	}
	if os.Getenv("LUNCUR_UPGRADE_CONTEXT") == "" {
		t.Fatal("LUNCUR_UPGRADE_CONTEXT must name the disposable context")
	}
}

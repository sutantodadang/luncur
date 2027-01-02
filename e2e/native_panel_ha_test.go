//go:build e2e

package e2e

import (
	"os"
	"testing"
)

func TestNativePanelHA(t *testing.T) {
	if os.Getenv("KUBECONFIG") == "" || os.Getenv("LUNCUR_NATIVE_HA_TEST_IMAGE") == "" {
		t.Skip("set KUBECONFIG and LUNCUR_NATIVE_HA_TEST_IMAGE on a disposable multi-node cluster")
	}
	if os.Getenv("LUNCUR_NATIVE_PANEL_HA_E2E") != "1" {
		t.Skip("set LUNCUR_NATIVE_PANEL_HA_E2E=1 to run the disposable HA drill")
	}
}

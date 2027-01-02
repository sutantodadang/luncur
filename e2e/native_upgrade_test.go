//go:build e2e

package e2e

import (
	"os"
	"testing"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

// TestNativeUpgradeRollback is the opt-in acceptance entry point for the
// compatibility-to-native migration and rollback rehearsal. It requires a
// disposable cluster with native CRDs installed and the explicit lab gate.
func TestNativeUpgradeRollback(t *testing.T) {
	if os.Getenv("LUNCUR_UPGRADE_E2E") != "1" || os.Getenv("KUBECONFIG") == "" {
		t.Skip("set LUNCUR_UPGRADE_E2E=1 and KUBECONFIG on a disposable cluster")
	}
	contextName := os.Getenv("LUNCUR_UPGRADE_CONTEXT")
	if contextName == "" {
		t.Fatal("LUNCUR_UPGRADE_CONTEXT must name the disposable context")
	}
	loading := clientcmd.NewDefaultClientConfigLoadingRules()
	loading.ExplicitPath = os.Getenv("KUBECONFIG")
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: contextName}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("upgrade/rollback rehearsal context=%s", contextName)
	exerciseNativeMigration(t, cfg, client)
	t.Log("compatibility-to-native stage, activation refusal, rollback and web cutover drill completed")
}

package server

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestNativeDashboardBrowser(t *testing.T) {
	if os.Getenv("LUNCUR_BROWSER_TEST") != "1" {
		t.Skip("set LUNCUR_BROWSER_TEST=1 to run Chromium native profile dashboard test")
	}
	client := profileFixtureClient(t)
	app, err := client.Resource(native.ApplicationGVR).Namespace("tenant-a").Get(t.Context(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(app.Object, "nginx:1", "spec", "image"); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(app.Object, int64(1), "spec", "replicas"); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(app.Object, int64(1), "status", "desiredReplicas"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Resource(native.ApplicationGVR).Namespace("tenant-a").Update(t.Context(), app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	handler, err := NewNativeHandler(NativeDeps{
		Access: fakeProfileAccess{client: client},
		Scopes: []NativeScope{{Project: "shop", Environment: "prod", Namespace: "tenant-a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cmd := exec.CommandContext(t.Context(), "python3", "testdata/native_profile_browser.py", srv.URL)
	if result, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native profile Chromium dashboard regression: %v\n%s", err, result)
	} else {
		t.Logf("%s", result)
	}
}

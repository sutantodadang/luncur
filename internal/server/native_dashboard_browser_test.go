package server

import (
	"net/http"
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
		t.Skip("set LUNCUR_BROWSER_TEST=1 to run Chromium native dashboard test")
	}
	f := newNativeTestFixture(t)
	seedEligibleNative(t, f)
	user, err := f.st.CreateUser("native-browser@b.co", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, f.st, user.ID)
	handler := f.s.handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/__test/native-status" {
			obj, err := f.dyn.Resource(native.ApplicationGVR).Namespace(f.env.Namespace).Get(r.Context(), f.app.Name, metav1.GetOptions{})
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			updated := obj.DeepCopy()
			_ = unstructured.SetNestedField(updated.Object, r.URL.Query().Get("status"), "status", "phase")
			if _, err := f.dyn.Resource(native.ApplicationGVR).Namespace(f.env.Namespace).Update(r.Context(), updated, metav1.UpdateOptions{}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	cmd := exec.CommandContext(t.Context(), "python3", "testdata/native_dashboard_browser.py", srv.URL, ck.Name, ck.Value)
	if result, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native Chromium dashboard regression: %v\n%s", err, result)
	} else {
		t.Logf("%s", result)
	}
}

package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"

	"github.com/sutantodadang/luncur/internal/secret"
)

// Optional real-browser regression test; no browser dependency is required for
// normal Go tests. Run with LUNCUR_BROWSER_TEST=1 and Python Playwright/Chromium.
func TestUIDashboardBrowser(t *testing.T) {
	if os.Getenv("LUNCUR_BROWSER_TEST") != "1" {
		t.Skip("set LUNCUR_BROWSER_TEST=1 to run the Chromium dashboard test")
	}
	st := newTestStore(t)
	sealer, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	ui := New(Deps{Store: st, Sealer: sealer})
	var app atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/__test/deploy" {
			if _, err := st.CreateDeployment(app.Load(), r.URL.Query().Get("status"), "nginx:1", 0); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		ui.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	admin := seedUserToken(t, st, "browser@b.co", "admin")
	seedWebAPI(t, srv, admin)
	id := appID(t, st, "web", "api")
	app.Store(id)
	if _, err := st.CreateDeployment(id, "live", "nginx:1", 0); err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		sealed, err := sealer.Seal([]byte("seed-value"))
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetEnv(id, fmt.Sprintf("LONG_ENV_VARIABLE_NAME_%d", i), sealed); err != nil {
			t.Fatal(err)
		}
	}
	u, err := st.GetUserByEmail("browser@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	cmd := exec.CommandContext(t.Context(), "python3", "testdata/dashboard_browser.py", srv.URL, ck.Name, ck.Value)
	if result, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Chromium dashboard regression: %v\n%s", err, result)
	} else {
		t.Logf("%s", result)
	}
}

package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNativeRouteRequiresReviewedIdentity(t *testing.T) {
	cmd := nativeRouteCmd()
	cmd.SetArgs([]string{"verify", "web", "--namespace", "demo", "--context", "staging"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--uid") {
		t.Fatalf("route verification accepted an implicit Application UID: %v", err)
	}
}

func TestNativeHTTPSProbeNoRedirect(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ready" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, "/ready", http.StatusFound)
	}))
	defer server.Close()
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	host := strings.TrimPrefix(server.URL, "https://")
	if err := probeNativeHTTPS(context.Background(), client, host, "/ready"); err != nil {
		t.Fatal(err)
	}
	if err := probeNativeHTTPS(context.Background(), client, host, "/redirect"); err == nil {
		t.Fatal("redirect was interpreted as successful health check")
	}
}

package exporters

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/audit/services"
)

func TestHTTPAuditExporterPostsMetadata(t *testing.T) {
	var got map[string]string
	var method, contentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, contentType = r.Method, r.Header.Get("Content-Type")
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<10))
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	exporter, err := NewHTTPAuditExporter(srv.URL+"/audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	record := services.Record{Email: "a@b.co", Action: "POST /v1/projects", Target: "/v1/projects"}
	if err := exporter.Export(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPost || contentType != "application/json" {
		t.Fatalf("method=%s content-type=%s", method, contentType)
	}
	if got["user_email"] != record.Email || got["action"] != record.Action || got["target"] != record.Target {
		t.Fatalf("payload = %+v", got)
	}
	if len(got) != 3 {
		t.Fatalf("unexpected exported fields: %+v", got)
	}
}

func TestHTTPAuditExporterFailureAndValidation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	exporter, err := NewHTTPAuditExporter(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := exporter.Export(context.Background(), services.Record{Email: "a@b.co"}); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("error = %v, want status error", err)
	}
	for _, bad := range []string{"", "ftp://collector/audit", "https://user:pass@collector/audit", "https://collector/audit#frag", "https:///audit"} {
		if _, err := NewHTTPAuditExporter(bad, nil); err == nil {
			t.Errorf("accepted invalid URL %q", bad)
		}
	}
}

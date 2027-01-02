package repositories

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestS3ArtifactRepositoryRejectsOversizeBeforeExcessWrite(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 32)))
	}))
	defer server.Close()
	repo := &S3ArtifactRepository{BaseURL: server.URL, Client: server.Client(), MaxBytes: 16}
	var out bytes.Buffer
	err := repo.Fetch(context.Background(), "v1", "sbom.json", &out)
	if err == nil || !strings.Contains(err.Error(), "exceeds size limit") {
		t.Fatalf("oversize fetch error = %v", err)
	}
	if out.Len() > 16 {
		t.Fatalf("wrote %d bytes beyond limit", out.Len())
	}
}

package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/history/repositories"
	"github.com/sutantodadang/luncur/internal/native"
)

type fakeHistoryRepo struct{ page repositories.Page }

func (f fakeHistoryRepo) List(context.Context, repositories.Query) (repositories.Page, error) {
	return f.page, nil
}

type fakeArtifactRepo struct {
	data []byte
}

func (f fakeArtifactRepo) Fetch(_ context.Context, _, _ string, dst io.Writer) error {
	_, err := dst.Write(f.data)
	return err
}

func TestScopedHistoryIsolationAndSignedCursor(t *testing.T) {
	now := time.Unix(1700000000, 0)
	repo := fakeHistoryRepo{page: repositories.Page{
		Items:    []repositories.Entry{{Kind: "audit", Namespace: "tenant-a"}, {Kind: "audit", Namespace: "tenant-b"}},
		Continue: "next-page",
	}}
	svc := &ScopedHistoryService{History: repo, Secret: []byte("secret"), Now: func() time.Time { return now }}
	page, err := svc.List(t.Context(), Query{Namespace: "tenant-a", Kind: "audit"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Namespace != "tenant-a" {
		t.Fatalf("cross-tenant entry leaked: %+v", page.Items)
	}
	if page.Continue == "" {
		t.Fatal("cursor not signed")
	}
	if _, err := svc.List(t.Context(), Query{Namespace: "tenant-a", Kind: "audit", Cursor: page.Continue + "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("tampered cursor error = %v", err)
	}
	if _, err := svc.List(t.Context(), Query{Namespace: "tenant-b", Kind: "audit", Cursor: page.Continue}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross-tenant cursor error = %v", err)
	}
	now = now.Add(16 * time.Minute)
	if _, err := svc.List(t.Context(), Query{Namespace: "tenant-a", Kind: "audit", Cursor: page.Continue}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expired cursor error = %v", err)
	}
}

func TestScopedHistoryStreamVerifiesDigestBeforeWriting(t *testing.T) {
	payload := []byte("artifact-bytes")
	sum := sha256.Sum256(payload)
	ref := native.ReleaseRef{Name: "v1", UID: "release-uid"}
	svc := &ScopedHistoryService{
		Artifacts: fakeArtifactRepo{data: payload},
		ResolveDigest: func(context.Context, native.ReleaseRef, string) (string, error) {
			return hex.EncodeToString(sum[:]), nil
		},
	}
	var out bytes.Buffer
	if err := svc.Stream(t.Context(), ref, "sbom.json", &out); err != nil || out.String() != string(payload) {
		t.Fatalf("valid artifact stream = %q, %v", out.String(), err)
	}
	svc.ResolveDigest = func(context.Context, native.ReleaseRef, string) (string, error) {
		return strings.Repeat("0", 64), nil
	}
	out.Reset()
	if err := svc.Stream(t.Context(), ref, "sbom.json", &out); err == nil {
		t.Fatal("checksum mismatch accepted")
	}
	if out.Len() != 0 {
		t.Fatalf("mismatched artifact bytes written: %q", out.String())
	}
}

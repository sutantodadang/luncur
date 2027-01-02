// Package services defines history and artifact service contracts.
package services

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/history/repositories"
	"github.com/sutantodadang/luncur/internal/native"
)

type ScopedHistoryService struct {
	History   repositories.HistoryRepository
	Artifacts repositories.ArtifactRepository
	Secret    []byte
	Now       func() time.Time
	// Disabled returns explicit disabled/unavailable instead of guessing.
	Disabled bool
	// ResolveDigest optionally returns the reviewed sha256 digest for the
	// referenced artifact. Artifact providers may also implement the optional
	// DigestProvider interface below.
	ResolveDigest func(ctx context.Context, ref native.ReleaseRef, artifact string) (string, error)
}

// DigestProvider is an optional repository capability. When present, Stream
// verifies bytes against the referenced sha256 before writing to the caller.
type DigestProvider interface {
	Digest(ctx context.Context, release, artifact string) (string, error)
}

type cursor struct {
	Namespace string `json:"n"`
	Kind      string `json:"k"`
	After     string `json:"a"`
	Expires   int64  `json:"e"`
}

func (s *ScopedHistoryService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *ScopedHistoryService) sign(payload string) string {
	m := hmac.New(sha256.New, s.Secret)
	_, _ = m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *ScopedHistoryService) encodeCursor(namespace, kind, after string) string {
	raw, _ := json.Marshal(cursor{Namespace: namespace, Kind: kind, After: after, Expires: s.now().Add(15 * time.Minute).Unix()})
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + s.sign(payload)
}

func (s *ScopedHistoryService) decodeCursor(token, namespace, kind string) (string, error) {
	if token == "" {
		return "", nil
	}
	var payload, sig string
	for i := len(token) - 1; i >= 0; i-- {
		if token[i] == '.' {
			payload, sig = token[:i], token[i+1:]
			break
		}
	}
	if payload == "" || !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return "", fmt.Errorf("%w: tampered cursor", ErrInvalid)
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("%w: invalid cursor", ErrInvalid)
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil {
		return "", fmt.Errorf("%w: invalid cursor", ErrInvalid)
	}
	if c.Namespace != namespace || c.Kind != kind || c.Expires < s.now().Unix() {
		return "", fmt.Errorf("%w: expired or cross-tenant cursor", ErrInvalid)
	}
	return c.After, nil
}

func (s *ScopedHistoryService) List(ctx context.Context, q Query) (Page, error) {
	if s.Disabled || s.History == nil {
		return Page{}, ErrDisabled
	}
	if q.Namespace == "" {
		return Page{}, fmt.Errorf("%w: namespace required", ErrInvalid)
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	switch q.Kind {
	case "", "logs", "audit", "artifacts":
	default:
		return Page{}, fmt.Errorf("%w: unknown kind", ErrInvalid)
	}
	after, err := s.decodeCursor(q.Cursor, q.Namespace, q.Kind)
	if err != nil {
		return Page{}, err
	}
	q.Cursor = after
	page, err := s.History.List(ctx, q)
	if err != nil {
		return Page{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	// Scope every returned entry to the requested namespace.
	out := page.Items[:0]
	for _, item := range page.Items {
		if item.Namespace == q.Namespace {
			out = append(out, item)
		}
	}
	page.Items = out
	if page.Continue != "" {
		page.Continue = s.encodeCursor(q.Namespace, q.Kind, page.Continue)
	}
	return page, nil
}

func (s *ScopedHistoryService) Stream(ctx context.Context, ref native.ReleaseRef, uri string, dst io.Writer) error {
	if s.Disabled || s.Artifacts == nil {
		return ErrDisabled
	}
	if ref.Name == "" || ref.UID == "" || uri == "" || dst == nil {
		return fmt.Errorf("%w: release reference and artifact required", ErrInvalid)
	}
	expected := ""
	if s.ResolveDigest != nil {
		digest, err := s.ResolveDigest(ctx, ref, uri)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		expected = strings.ToLower(strings.TrimPrefix(digest, "sha256:"))
	} else if provider, ok := s.Artifacts.(DigestProvider); ok {
		digest, err := provider.Digest(ctx, ref.Name, uri)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		expected = strings.ToLower(strings.TrimPrefix(digest, "sha256:"))
	}
	tmp, err := os.CreateTemp("", "luncur-artifact-*")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	hash := sha256.New()
	if err := s.Artifacts.Fetch(ctx, ref.Name, uri, io.MultiWriter(tmp, hash)); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if expected != "" {
		if hex.EncodeToString(hash.Sum(nil)) != expected {
			return fmt.Errorf("%w: artifact checksum mismatch", ErrUnavailable)
		}
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if _, err := io.Copy(dst, tmp); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

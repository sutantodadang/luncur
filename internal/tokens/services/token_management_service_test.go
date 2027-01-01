package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/tokens/repositories"
)

type fakeTokenRepository struct {
	createdHash string
	createdExp  time.Time
	createErr   error
	user        repositories.User
	userErr     error
	list        []repositories.TokenInfo
	revokeErr   error
}

func (f *fakeTokenRepository) Create(_ context.Context, _ int64, hash, _ string, expiresAt time.Time) error {
	f.createdHash, f.createdExp = hash, expiresAt
	return f.createErr
}
func (f *fakeTokenRepository) UserForHash(context.Context, string) (repositories.User, error) {
	return f.user, f.userErr
}
func (f *fakeTokenRepository) List(context.Context, int64) ([]repositories.TokenInfo, error) {
	return f.list, nil
}
func (f *fakeTokenRepository) Revoke(context.Context, int64, int64) error { return f.revokeErr }

func TestTokenServiceCreatesHashedTokensWithLifetimes(t *testing.T) {
	repo := &fakeTokenRepository{}
	svc := NewTokenManagementService(repo)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	tok, err := svc.CreateAPI(context.Background(), 1, "login")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok, "lcr_") || len(tok) != 4+64 {
		t.Fatalf("bad token format: %q", tok)
	}
	sum := sha256.Sum256([]byte(tok))
	if repo.createdHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("stored hash = %q, want sha256 of plaintext", repo.createdHash)
	}
	if !repo.createdExp.Equal(now.Add(90 * 24 * time.Hour)) {
		t.Fatalf("api expiry = %s", repo.createdExp)
	}
	if _, err := svc.CreateSession(context.Background(), 1, "session"); err != nil {
		t.Fatal(err)
	}
	if !repo.createdExp.Equal(now.Add(7 * 24 * time.Hour)) {
		t.Fatalf("session expiry = %s", repo.createdExp)
	}
	repo.createErr = errors.New("insert failed")
	if _, err := svc.CreateAPI(context.Background(), 1, "x"); err == nil {
		t.Fatal("expected create error")
	}
}

func TestTokenServiceAuthenticateAndRevoke(t *testing.T) {
	repo := &fakeTokenRepository{user: repositories.User{ID: 4, Email: "a@b.co", Role: "member"}}
	svc := NewTokenManagementService(repo)
	if u, err := svc.Authenticate(context.Background(), "lcr_token"); err != nil || u.ID != 4 {
		t.Fatalf("auth = %+v, %v", u, err)
	}
	repo.userErr = repositories.ErrAuthFailed
	if _, err := svc.Authenticate(context.Background(), "bad"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("bad auth error = %v", err)
	}
	repo.revokeErr = repositories.ErrNotFound
	if err := svc.Revoke(context.Background(), 1, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke error = %v", err)
	}
	repo.list = []repositories.TokenInfo{{ID: 1}}
	if list, err := svc.List(context.Background(), 1); err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

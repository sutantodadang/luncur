package services

import (
	"context"
	"errors"
	"testing"
	"time"

	authrepositories "github.com/sutantodadang/luncur/internal/auth/repositories"
)

type fakeUsers struct {
	user          authrepositories.User
	err           error
	calls         int
	emailPassword string
}

func (f *fakeUsers) Authenticate(_ context.Context, email, password string) (authrepositories.User, error) {
	f.calls++
	f.emailPassword = email + ":" + password
	return f.user, f.err
}

type fakeTokens struct {
	token       string
	issueErr    error
	issuedFor   int64
	issuedName  string
	issueCalls  int
	user        authrepositories.User
	validateErr error
	validated   string
	validateN   int
}

func (f *fakeTokens) IssueAPI(_ context.Context, userID int64, name string) (string, error) {
	f.issueCalls++
	f.issuedFor = userID
	f.issuedName = name
	return f.token, f.issueErr
}

func (f *fakeTokens) Validate(_ context.Context, plaintext string) (authrepositories.User, error) {
	f.validateN++
	f.validated = plaintext
	return f.user, f.validateErr
}

type fakeLimiter struct {
	allow bool
	key   string
	calls int
}

func (f *fakeLimiter) Allow(key string) bool {
	f.calls++
	f.key = key
	return f.allow
}

func TestLoginSuccess(t *testing.T) {
	fixed := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	users := &fakeUsers{user: authrepositories.User{ID: 7, Email: "a@b.co", Role: "member"}}
	tokens := &fakeTokens{token: "lcr_tok"}
	svc := NewService(Dependencies{Users: users, Tokens: tokens, Clock: func() time.Time { return fixed }})

	res, err := svc.Login(context.Background(), "a@b.co", "pw123456")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if res.Token != "lcr_tok" || res.User.ID != 7 || res.User.Email != "a@b.co" {
		t.Fatalf("result = %+v", res)
	}
	if !res.AuthenticatedAt.Equal(fixed) {
		t.Fatalf("AuthenticatedAt = %v, want %v", res.AuthenticatedAt, fixed)
	}
	if tokens.issuedFor != 7 || tokens.issuedName != "login" {
		t.Fatalf("issued for %d name %q", tokens.issuedFor, tokens.issuedName)
	}
	if users.emailPassword != "a@b.co:pw123456" {
		t.Fatalf("authenticate args = %q", users.emailPassword)
	}
}

func TestLoginAuthFailed(t *testing.T) {
	users := &fakeUsers{err: authrepositories.ErrAuthFailed}
	tokens := &fakeTokens{token: "unused"}
	svc := NewService(Dependencies{Users: users, Tokens: tokens})

	_, err := svc.Login(context.Background(), "a@b.co", "wrong")
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("err = %v, want ErrAuthFailed", err)
	}
	if tokens.issueCalls != 0 {
		t.Fatalf("issued token on auth failure")
	}
}

func TestLoginBackendErrorWrapped(t *testing.T) {
	users := &fakeUsers{err: errors.New("db down")}
	svc := NewService(Dependencies{Users: users, Tokens: &fakeTokens{}})

	_, err := svc.Login(context.Background(), "a@b.co", "pw")
	if err == nil || errors.Is(err, ErrAuthFailed) || !errors.Is(err, users.err) {
		t.Fatalf("err = %v, want wrapped backend error", err)
	}
}

func TestLoginTokenIssueError(t *testing.T) {
	users := &fakeUsers{user: authrepositories.User{ID: 1}}
	tokens := &fakeTokens{issueErr: errors.New("insert failed")}
	svc := NewService(Dependencies{Users: users, Tokens: tokens})

	_, err := svc.Login(context.Background(), "a@b.co", "pw")
	if err == nil || !errors.Is(err, tokens.issueErr) {
		t.Fatalf("err = %v, want issue error", err)
	}
}

func TestAllowLoginRateLimited(t *testing.T) {
	limiter := &fakeLimiter{allow: false}
	svc := NewService(Dependencies{RateLimiter: limiter})

	if err := svc.AllowLogin("1.2.3.4"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("err = %v, want ErrRateLimited", err)
	}
	if limiter.key != "1.2.3.4" || limiter.calls != 1 {
		t.Fatalf("limiter calls=%d key=%q", limiter.calls, limiter.key)
	}

	limiter.allow = true
	if err := svc.AllowLogin("1.2.3.4"); err != nil {
		t.Fatalf("allowed err = %v", err)
	}
}

func TestValidateToken(t *testing.T) {
	tokens := &fakeTokens{user: authrepositories.User{ID: 3, Email: "u@b.co", Role: "admin"}}
	svc := NewService(Dependencies{Tokens: tokens})

	u, err := svc.ValidateToken(context.Background(), "lcr_abc")
	if err != nil || u.Email != "u@b.co" || tokens.validated != "lcr_abc" {
		t.Fatalf("u=%+v err=%v validated=%q", u, err, tokens.validated)
	}

	tokens.validateErr = errors.New("expired")
	if _, err := svc.ValidateToken(context.Background(), "lcr_abc"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("err = %v, want ErrInvalidToken", err)
	}
}

func TestRequireAdmin(t *testing.T) {
	svc := NewService(Dependencies{})
	if err := svc.RequireAdmin(User{Role: "admin"}); err != nil {
		t.Fatalf("admin err = %v", err)
	}
	if err := svc.RequireAdmin(User{Role: "member"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member err = %v, want ErrForbidden", err)
	}
}

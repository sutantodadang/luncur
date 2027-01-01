// Package services contains login and token authentication policy.
package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	authrepositories "github.com/sutantodadang/luncur/internal/auth/repositories"
)

var (
	ErrAuthFailed   = authrepositories.ErrAuthFailed
	ErrInvalidToken = authrepositories.ErrInvalidToken
	ErrRateLimited  = errors.New("rate limited")
	ErrForbidden    = errors.New("admin role required")
)

type User = authrepositories.User

type LoginResult struct {
	User            User
	Token           string
	AuthenticatedAt time.Time
}

type Service interface {
	AllowLogin(ip string) error
	Login(ctx context.Context, email, password string) (LoginResult, error)
	ValidateToken(ctx context.Context, token string) (User, error)
	RequireAdmin(u User) error
}

type Dependencies struct {
	Users       authrepositories.UserRepository
	Tokens      authrepositories.TokenRepository
	RateLimiter authrepositories.RateLimiter
	Clock       func() time.Time
}

type AuthService struct {
	users   authrepositories.UserRepository
	tokens  authrepositories.TokenRepository
	limiter authrepositories.RateLimiter
	clock   func() time.Time
}

func NewService(deps Dependencies) *AuthService {
	clock := deps.Clock
	if clock == nil {
		clock = time.Now
	}
	return &AuthService{
		users:   deps.Users,
		tokens:  deps.Tokens,
		limiter: deps.RateLimiter,
		clock:   clock,
	}
}

func (s *AuthService) AllowLogin(ip string) error {
	if s.limiter != nil && !s.limiter.Allow(ip) {
		return ErrRateLimited
	}
	return nil
}

func (s *AuthService) Login(ctx context.Context, email, password string) (LoginResult, error) {
	u, err := s.users.Authenticate(ctx, email, password)
	if err != nil {
		if errors.Is(err, authrepositories.ErrAuthFailed) {
			return LoginResult{}, ErrAuthFailed
		}
		return LoginResult{}, fmt.Errorf("authenticate: %w", err)
	}
	tok, err := s.tokens.IssueAPI(ctx, u.ID, "login")
	if err != nil {
		return LoginResult{}, fmt.Errorf("create token: %w", err)
	}
	return LoginResult{User: u, Token: tok, AuthenticatedAt: s.clock()}, nil
}

func (s *AuthService) ValidateToken(ctx context.Context, token string) (User, error) {
	u, err := s.tokens.Validate(ctx, token)
	if err != nil {
		return User{}, ErrInvalidToken
	}
	return u, nil
}

func (s *AuthService) RequireAdmin(u User) error {
	if u.Role != "admin" {
		return ErrForbidden
	}
	return nil
}

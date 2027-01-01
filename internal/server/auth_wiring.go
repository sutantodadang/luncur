package server

import (
	"time"

	authrepositories "github.com/sutantodadang/luncur/internal/auth/repositories"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newAuthService(st *store.Store) authservices.Service {
	var users authrepositories.UserRepository
	if st != nil {
		users = authrepositories.NewStoreUserRepository(st)
	}
	var tokens authrepositories.TokenRepository
	if s.tokens != nil {
		tokens = authrepositories.NewTokenServiceRepository(s.tokens)
	}
	var limiter authrepositories.RateLimiter
	if s.loginLimiter != nil {
		limiter = authrepositories.RateLimiterFunc(func(ip string) bool { return s.loginLimiter.allow(ip) })
	}
	return authservices.NewService(authservices.Dependencies{
		Users:       users,
		Tokens:      tokens,
		RateLimiter: limiter,
		Clock:       func() time.Time { return s.nowFn() },
	})
}

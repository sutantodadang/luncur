package server

import (
	"net/http"
	"time"

	ratelimitservices "github.com/sutantodadang/luncur/internal/ratelimit/services"
)

// loginLimit/loginWindow bound POST /v1/login to loginLimit attempts per
// IP per fixed window - brute-force guard, not a fairness scheduler.
const (
	loginLimit  = ratelimitservices.LoginLimit
	loginWindow = ratelimitservices.LoginWindow
)

type rateLimiter struct {
	*ratelimitservices.Limiter
}

func newRateLimiter(now func() time.Time) *rateLimiter {
	return newRateLimiterWithLimit(now, loginLimit)
}

func newRateLimiterWithLimit(now func() time.Time, limit int) *rateLimiter {
	return &rateLimiter{Limiter: ratelimitservices.NewLimiter(now, limit)}
}

func (l *rateLimiter) allow(ip string) bool {
	return l.Allow(ip)
}

// rateLimited wraps a handler with the per-IP login limiter.
func (s *server) rateLimited(next http.HandlerFunc) http.HandlerFunc {
	return s.loginLimiter.Middleware(next, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":"rate_limited","message":"too many attempts, retry later"}`))
	})
}

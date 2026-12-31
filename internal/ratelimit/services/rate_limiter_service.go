// Package services contains the fixed-window per-IP rate limiter.
package services

import (
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	// LoginLimit and LoginWindow bound POST /v1/login to LoginLimit attempts
	// per IP per fixed window - brute-force guard, not a fairness scheduler.
	LoginLimit  = 10
	LoginWindow = time.Minute
)

type Limiter struct {
	mu    sync.Mutex
	hits  map[string]int
	reset time.Time
	now   func() time.Time
	// limit is hits per window per IP (0 = LoginLimit).
	limit int
}

// NewLimiter builds a limiter with limit hits per window per IP.
func NewLimiter(now func() time.Time, limit int) *Limiter {
	if limit == 0 {
		limit = LoginLimit
	}
	return &Limiter{hits: map[string]int{}, now: now, limit: limit}
}

// Allow counts a hit for ip and reports whether it is within the limit.
// The whole map resets when the window rolls over (fixed window: cheap,
// worst case 2x burst at the boundary - fine for a login guard).
func (l *Limiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.now()
	if n.After(l.reset) {
		l.hits = map[string]int{}
		l.reset = n.Add(LoginWindow)
	}
	l.hits[ip]++
	return l.hits[ip] <= l.limit
}

// ClientIP extracts the IP from RemoteAddr, falling back to the raw value.
func ClientIP(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ip
}

// Middleware wraps next with per-IP limiting, calling onLimited when blocked.
func (l *Limiter) Middleware(next http.HandlerFunc, onLimited http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !l.Allow(ClientIP(r)) {
			onLimited(w, r)
			return
		}
		next(w, r)
	}
}

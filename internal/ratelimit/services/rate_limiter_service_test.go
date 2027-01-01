package services

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLimiterAllowsThenBlocks(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	l := NewLimiter(func() time.Time { return now }, 0)
	for i := 0; i < LoginLimit; i++ {
		if !l.Allow("1.2.3.4") {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("attempt over limit should be blocked")
	}
	if !l.Allow("5.6.7.8") {
		t.Fatal("other IP must not be affected")
	}
	now = now.Add(LoginWindow + time.Second)
	if !l.Allow("1.2.3.4") {
		t.Fatal("window expiry must reset the counter")
	}
}

func TestMiddlewareLimitsByClientIP(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	l := NewLimiter(func() time.Time { return now }, 1)
	nextCalls, limitedCalls := 0, 0
	h := l.Middleware(
		func(w http.ResponseWriter, r *http.Request) {
			nextCalls++
			w.WriteHeader(http.StatusOK)
		},
		func(w http.ResponseWriter, r *http.Request) {
			limitedCalls++
			w.WriteHeader(http.StatusTooManyRequests)
		},
	)
	call := func(remote string) int {
		req := httptest.NewRequest(http.MethodPost, "/v1/login", nil)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec.Code
	}
	if got := call("1.2.3.4:1111"); got != http.StatusOK {
		t.Fatalf("first attempt status = %d, want 200", got)
	}
	if got := call("1.2.3.4:2222"); got != http.StatusTooManyRequests {
		t.Fatalf("second attempt from same IP status = %d, want 429", got)
	}
	if got := call("5.6.7.8:3333"); got != http.StatusOK {
		t.Fatalf("other IP status = %d, want 200", got)
	}
	if got := call("9.9.9.9"); got != http.StatusOK {
		t.Fatalf("raw remote addr status = %d, want 200", got)
	}
	if nextCalls != 3 || limitedCalls != 1 {
		t.Fatalf("calls = (%d next, %d limited), want (3, 1)", nextCalls, limitedCalls)
	}
}

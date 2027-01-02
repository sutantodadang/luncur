package metrics

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

func routeClass(path string) string {
	switch {
	case strings.HasPrefix(path, "/ui/static/"):
		return "static"
	case strings.HasPrefix(path, "/ui/"):
		return "ui"
	case strings.HasPrefix(path, "/v1/"):
		return "api"
	default:
		return "other"
	}
}

func methodClass(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

func statusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	case code >= 200:
		return "2xx"
	default:
		return "1xx"
	}
}

type statusCapture struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusCapture) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusCapture) Write(b []byte) (int, error) {
	if !s.wrote {
		s.status = http.StatusOK
		s.wrote = true
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusCapture) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusCapture) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := s.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, fmt.Errorf("hijacking not supported")
}

func (s *statusCapture) Push(target string, opts *http.PushOptions) error {
	if p, ok := s.ResponseWriter.(http.Pusher); ok {
		return p.Push(target, opts)
	}
	return http.ErrNotSupported
}

func (s *statusCapture) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// ObserveHTTP wraps a serving handler with bounded fixed-enum HTTP metrics.
// Labels never include raw paths, query strings, UIDs or tenant identifiers.
func ObserveHTTP(reg *Registry, next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	if reg == nil {
		return next
	}
	requests := reg.CounterVec("luncur_http_requests_total", "HTTP requests by method, route class and status class.", "method", "route_class", "status")
	duration := reg.HistogramVec("luncur_http_request_duration_seconds", "HTTP request duration by method and route class.", nil, "method", "route_class")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		capture := &statusCapture{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			mc := methodClass(r.Method)
			rc := routeClass(r.URL.Path)
			requests.With(mc, rc, statusClass(capture.status)).Inc()
			duration.With(mc, rc).Observe(time.Since(start).Seconds())
		}()
		next.ServeHTTP(capture, r)
	})
}

// Package routers registers the audit HTTP API and UI routes and middleware.
package routers

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/audit/services"
)

// Info is planted into the request context (as a pointer) so inner layers can
// supply the resolved user and matched route to the audit middleware.
type Info struct {
	Email   string
	Pattern string
}

type auditCtxKey struct{}

// FromContext returns the audit Info planted in ctx, or nil when the request
// is not being audited (GET/HEAD/OPTIONS, or detached in-process calls).
func FromContext(ctx context.Context) *Info {
	v, _ := ctx.Value(auditCtxKey{}).(*Info)
	return v
}

// WithoutAudit detaches an in-process call from an outer request's audit row.
func WithoutAudit(ctx context.Context) context.Context {
	return context.WithValue(ctx, auditCtxKey{}, (*Info)(nil))
}

// WithInfo attaches info to ctx; used by in-process dispatch and tests.
func WithInfo(ctx context.Context, info *Info) context.Context {
	return context.WithValue(ctx, auditCtxKey{}, info)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Middleware records one audit row per successful mutating request
// (POST/PUT/DELETE, a resolved user, response status < 400). GET/HEAD/OPTIONS
// pass through untouched so streaming writers are not wrapped.
func Middleware(service services.AuditService, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		info := &Info{}
		ctx := context.WithValue(r.Context(), auditCtxKey{}, info)
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r.WithContext(ctx))
		if info.Email == "" || rec.status >= 400 || service == nil {
			return
		}
		action := info.Pattern
		if action == "" {
			action = r.Method + " " + r.URL.Path
		}
		// Invite tokens ride in the path; store the route pattern instead.
		target := r.URL.Path
		if strings.Contains(info.Pattern, "{token}") {
			target = info.Pattern
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if err := service.Record(writeCtx, services.Record{Email: info.Email, Action: action, Target: target}); err != nil {
			log.Printf("audit record: %v", err)
		}
	})
}

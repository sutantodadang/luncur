// Package routers registers login and authentication middleware for the API.
package routers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	auditrouters "github.com/sutantodadang/luncur/internal/audit/routers"
	authrepositories "github.com/sutantodadang/luncur/internal/auth/repositories"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	ratelimitservices "github.com/sutantodadang/luncur/internal/ratelimit/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service authservices.Service
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("POST /v1/login", LoginHandler(d.Service))
}

func LoginHandler(svc authservices.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := svc.AllowLogin(ratelimitservices.ClientIP(r)); err != nil {
			writeRateLimited(w)
			return
		}
		var req struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		res, err := svc.Login(r.Context(), req.Email, req.Password)
		if err != nil {
			if errors.Is(err, authservices.ErrAuthFailed) {
				writeError(w, http.StatusUnauthorized, "auth_failed", "wrong email or password")
				return
			}
			log.Printf("login %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		if info := auditrouters.FromContext(r.Context()); info != nil {
			info.Email = res.User.Email
			info.Pattern = "POST /v1/login"
		}
		writeJSON(w, http.StatusOK, map[string]string{"token": res.Token})
	}
}

// Authed wraps a handler with bearer-token authentication. trustedActor is
// the server's in-process AI actor seam; it is only non-nil for calls planted
// by server code.
func Authed(svc authservices.Service, trustedActor func(context.Context) (store.User, bool), next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if trustedActor != nil {
			if a, ok := trustedActor(r.Context()); ok {
				if info := auditrouters.FromContext(r.Context()); info != nil {
					info.Email = a.Email
					info.Pattern = r.Pattern + " (via ai)"
				}
				next(w, r, a)
				return
			}
		}
		const prefix = "Bearer "
		var tok string
		if h := r.Header.Get("Authorization"); len(h) > len(prefix) && h[:len(prefix)] == prefix {
			tok = h[len(prefix):]
		} else if ck, err := r.Cookie("luncur_session"); err == nil {
			tok = ck.Value
		}
		if tok == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing bearer token or session")
			return
		}
		tu, err := svc.ValidateToken(r.Context(), tok)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid token")
			return
		}
		u := store.User{ID: tu.ID, Email: tu.Email, Role: tu.Role}
		if info := auditrouters.FromContext(r.Context()); info != nil {
			info.Email = u.Email
			info.Pattern = r.Pattern
		}
		next(w, r, u)
	}
}

func AdminOnly(svc authservices.Service, trustedActor func(context.Context) (store.User, bool), next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return Authed(svc, trustedActor, func(w http.ResponseWriter, r *http.Request, u store.User) {
		if err := svc.RequireAdmin(authrepositories.User{ID: u.ID, Email: u.Email, Role: u.Role}); err != nil {
			writeError(w, http.StatusForbidden, "forbidden", "admin role required")
			return
		}
		next(w, r, u)
	})
}

func writeRateLimited(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"error":"rate_limited","message":"too many attempts, retry later"}`))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": msg},
	})
}

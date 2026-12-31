package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	auditrouters "github.com/sutantodadang/luncur/internal/audit/routers"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	u, err := s.st.Authenticate(req.Email, req.Password)
	if errors.Is(err, store.ErrAuthFailed) {
		writeError(w, http.StatusUnauthorized, "auth_failed", "wrong email or password")
		return
	}
	if err != nil {
		log.Printf("login authenticate: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	tok, err := s.tokens.CreateAPI(r.Context(), u.ID, "login")
	if err != nil {
		log.Printf("login create token: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	if info := auditrouters.FromContext(r.Context()); info != nil {
		info.Email = u.Email
		info.Pattern = "POST /v1/login"
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": tok})
}

// authed wraps a handler with bearer-token authentication.
func (s *server) authed(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// An in-process call the AI assistant makes on a user's behalf
		// (aiCallTool): the identity was verified when the user reached the
		// assistant, and only server code can plant this context value. The
		// audit row carries the user plus a "via ai" marker.
		if a, ok := r.Context().Value(aiActorKey{}).(*aiActor); ok {
			if info := auditrouters.FromContext(r.Context()); info != nil {
				info.Email = a.user.Email
				info.Pattern = r.Pattern + " (via ai)"
			}
			next(w, r, a.user)
			return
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
		tu, err := s.tokens.Authenticate(r.Context(), tok)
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

func (s *server) adminOnly(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return s.authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if u.Role != "admin" {
			writeError(w, http.StatusForbidden, "forbidden", "admin role required")
			return
		}
		next(w, r, u)
	})
}

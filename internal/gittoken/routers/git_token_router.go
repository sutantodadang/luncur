// Package routers registers git token API routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/gittoken/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service    services.Service
	Authed     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveApp func(http.ResponseWriter, *http.Request, store.User) (services.App, bool)
}

type Router struct {
	deps Dependencies
}

func NewRouter(d Dependencies) *Router {
	return &Router{deps: d}
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	rt := NewRouter(d)
	set := d.Authed(rt.HandleSet)
	del := d.Authed(rt.HandleDelete)
	mux.HandleFunc("PUT /v1/projects/{project}/apps/{app}/git-token", set)
	mux.HandleFunc("PUT /v1/projects/{project}/envs/{env}/apps/{app}/git-token", set)
	mux.HandleFunc("DELETE /v1/projects/{project}/apps/{app}/git-token", del)
	mux.HandleFunc("DELETE /v1/projects/{project}/envs/{env}/apps/{app}/git-token", del)
}

// HandleSet seals and stores an app's private-repo clone token. The token is
// write-only — there is no GET, matching how it's sealed at rest and never
// returned to the client.
func (rt *Router) HandleSet(w http.ResponseWriter, r *http.Request, u store.User) {
	app, ok := rt.deps.ResolveApp(w, r, u)
	if !ok {
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if req.Token == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "token is required")
		return
	}
	if err := rt.deps.Service.Set(r.Context(), app, req.Token); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleDelete clears an app's stored git token.
func (rt *Router) HandleDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	app, ok := rt.deps.ResolveApp(w, r, u)
	if !ok {
		return
	}
	if err := rt.deps.Service.Clear(r.Context(), app); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// WriteError maps git token service errors to the API error envelope.
func WriteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrAppEjected):
		writeError(w, http.StatusConflict, "app_ejected", services.ErrAppEjected.Error())
	case errors.Is(err, services.ErrGitTokenNeedsGit):
		writeError(w, http.StatusBadRequest, "bad_request", services.ErrGitTokenNeedsGit.Error())
	case errors.Is(err, services.ErrSealerUnavailable):
		writeError(w, http.StatusServiceUnavailable, "sealer_unavailable", "sealer is not configured")
	default:
		log.Printf("git token: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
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

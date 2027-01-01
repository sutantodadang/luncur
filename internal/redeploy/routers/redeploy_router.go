// Package routers registers redeploy API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/redeploy/repositories"
	"github.com/sutantodadang/luncur/internal/redeploy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type ResolvedAPI struct {
	Project     repositories.Project
	Environment repositories.Environment
	App         repositories.App
}

type ResolvedUI struct {
	Project repositories.Project
	App     repositories.App
}

type Dependencies struct {
	Service      services.Service
	Authed       func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage       func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveAPI   func(http.ResponseWriter, *http.Request, store.User) (ResolvedAPI, bool)
	ResolveUI    func(http.ResponseWriter, *http.Request, store.User) (ResolvedUI, bool)
	ResolveUIEnv func(http.ResponseWriter, repositories.Project, repositories.App) (repositories.Environment, bool)
	CheckKube    func(http.ResponseWriter) bool
	CheckKubeUI  func(http.ResponseWriter) bool
	StatusWord   func(repositories.Deployment) string
	AppURL       func(repositories.App, repositories.Environment, repositories.Project) string
	Flash        func(http.ResponseWriter, string, string)
	RedirectUI   func(http.ResponseWriter, *http.Request, repositories.Project, repositories.App)
}

type Router struct {
	deps Dependencies
}

func NewRouter(d Dependencies) *Router {
	return &Router{deps: d}
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	rt := NewRouter(d)
	redeployAPI := d.Authed(rt.HandleRedeploy)
	redeployUI := d.UIPage(rt.HandleUIRedeploy)
	mux.HandleFunc("POST /v1/projects/{project}/apps/{app}/redeploy", redeployAPI)
	mux.HandleFunc("POST /v1/projects/{project}/envs/{env}/apps/{app}/redeploy", redeployAPI)
	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/redeploy", redeployUI)
}

// HandleRedeploy re-rolls the app's current release. Git apps answer 202
// (async build); image apps answer 200 (synchronous apply).
func (rt *Router) HandleRedeploy(w http.ResponseWriter, r *http.Request, u store.User) {
	res, ok := rt.deps.ResolveAPI(w, r, u)
	if !ok {
		return
	}
	if !rt.deps.CheckKube(w) {
		return
	}
	d, err := rt.deps.Service.Redeploy(r.Context(), res.Project, res.Environment, res.App, u.ID)
	if err != nil {
		WriteError(w, err)
		return
	}
	if res.App.SourceType == "git" {
		writeJSON(w, http.StatusAccepted, map[string]any{"deployment_id": d.ID, "seq": d.Seq, "status": "building"})
		return
	}
	status := d.Status
	if rt.deps.StatusWord != nil {
		status = rt.deps.StatusWord(d)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deployment_id": d.ID,
		"seq":           d.Seq,
		"status":        status,
		"url":           rt.deps.AppURL(res.App, res.Environment, res.Project),
	})
}

// HandleUIRedeploy is HandleRedeploy's UI twin: same redeploy core, flash +
// redirect back to the app page instead of a JSON envelope.
func (rt *Router) HandleUIRedeploy(w http.ResponseWriter, r *http.Request, u store.User) {
	res, ok := rt.deps.ResolveUI(w, r, u)
	if !ok {
		return
	}
	if !rt.deps.CheckKubeUI(w) {
		return
	}
	env, ok := rt.deps.ResolveUIEnv(w, res.Project, res.App)
	if !ok {
		return
	}
	if _, err := rt.deps.Service.Redeploy(r.Context(), res.Project, env, res.App, u.ID); err != nil {
		switch {
		case errors.Is(err, services.ErrAppEjected):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.Is(err, services.ErrNoDeployYet):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.Is(err, services.ErrBuildUnavailable):
			http.Error(w, "server has no data directory configured", http.StatusServiceUnavailable)
		default:
			log.Printf("ui redeploy: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
		}
		return
	}
	rt.deps.Flash(w, "ok", "redeploy started")
	rt.deps.RedirectUI(w, r, res.Project, res.App)
}

// WriteError maps redeploy service errors to the API error envelope.
func WriteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrAppEjected):
		writeError(w, http.StatusConflict, "app_ejected", services.ErrAppEjected.Error())
	case errors.Is(err, services.ErrNoDeployYet):
		writeError(w, http.StatusConflict, "no_deploy", services.ErrNoDeployYet.Error())
	case errors.Is(err, services.ErrKubeUnavailable):
		writeError(w, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured")
	case errors.Is(err, services.ErrBuildUnavailable):
		writeError(w, http.StatusServiceUnavailable, "build_unavailable", "server has no data directory configured")
	default:
		log.Printf("redeploy: %v", err)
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

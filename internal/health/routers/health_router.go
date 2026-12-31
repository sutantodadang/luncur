// Package routers registers app health route handlers.
package routers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/sutantodadang/luncur/internal/health/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Resolved struct {
	App  services.App
	Sync func(context.Context, services.App) error
}

type UIResolved struct {
	App      services.App
	Sync     func(context.Context, services.App) error
	Redirect func(http.ResponseWriter, *http.Request)
}

type Dependencies struct {
	Service    services.HealthService
	Authed     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveAPI func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool)
	ResolveUI  func(http.ResponseWriter, *http.Request, store.User) (UIResolved, bool)
	Flash      func(http.ResponseWriter, string, string)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	api := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveAPI(w, r, u)
		if !ok {
			return
		}
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if err := d.Service.SetHealth(r.Context(), res.App, req.Path, res.Sync); err != nil {
			switch {
			case errors.Is(err, services.ErrAppEjected):
				writeError(w, http.StatusConflict, "app_ejected", err.Error())
			case errors.Is(err, services.ErrKindMismatch):
				writeError(w, http.StatusBadRequest, "kind_mismatch", err.Error())
			default:
				writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"health_path": req.Path})
	})
	mux.HandleFunc("POST /v1/projects/{project}/apps/{app}/health", api)
	mux.HandleFunc("POST /v1/projects/{project}/envs/{env}/apps/{app}/health", api)
	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/health", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveUI(w, r, u)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		if err := d.Service.SetHealth(r.Context(), res.App, r.PostFormValue("health_path"), res.Sync); err != nil {
			if errors.Is(err, services.ErrAppEjected) {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		d.Flash(w, "ok", "health check saved")
		res.Redirect(w, r)
	}))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

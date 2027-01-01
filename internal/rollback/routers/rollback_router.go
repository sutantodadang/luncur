// Package routers registers rollback API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/rollback/repositories"
	"github.com/sutantodadang/luncur/internal/rollback/services"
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
	Service       services.Service
	Authed        func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage        func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveAPI    func(http.ResponseWriter, *http.Request, store.User) (ResolvedAPI, bool)
	ResolveUI     func(http.ResponseWriter, *http.Request, store.User) (ResolvedUI, bool)
	ResolveUIEnv  func(http.ResponseWriter, repositories.Project, repositories.App) (repositories.Environment, bool)
	CheckKube     func(http.ResponseWriter) bool
	CheckKubeUI   func(http.ResponseWriter) bool
	ValidDeployID func(string) bool
	Flash         func(http.ResponseWriter, string, string)
	RedirectUI    func(http.ResponseWriter, *http.Request, repositories.Project, repositories.App)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	rollbackAPI := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveAPI(w, r, u)
		if !ok {
			return
		}
		if !d.CheckKube(w) {
			return
		}
		var req struct {
			DeployID string `json:"deploy_id"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
				writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
				return
			}
		}
		if req.DeployID != "" && !d.ValidDeployID(req.DeployID) {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid deploy id")
			return
		}
		dep, err := d.Service.Rollback(r.Context(), res.Project, res.Environment, res.App, u.ID, req.DeployID)
		if err != nil {
			var missing *services.ImageMissingError
			var regErr *services.RegistryCheckError
			switch {
			case errors.Is(err, services.ErrAppEjected):
				writeError(w, http.StatusConflict, "app_ejected", services.ErrAppEjected.Error())
			case errors.Is(err, services.ErrNotFound):
				writeError(w, http.StatusNotFound, "not_found", "no such deployment for this app")
			case errors.Is(err, services.ErrNoRollbackTarget):
				writeError(w, http.StatusConflict, "no_target", services.ErrNoRollbackTarget.Error())
			case errors.As(err, &missing):
				writeError(w, http.StatusConflict, "image_missing", missing.Error())
			case errors.As(err, &regErr):
				writeError(w, http.StatusBadGateway, "registry_error", "could not verify image in registry")
			default:
				log.Printf("rollback: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"deployment_id": dep.ID, "seq": dep.Seq, "status": dep.Status})
	})
	mux.HandleFunc("POST /v1/projects/{project}/apps/{app}/rollback", rollbackAPI)
	mux.HandleFunc("POST /v1/projects/{project}/envs/{env}/apps/{app}/rollback", rollbackAPI)

	rollbackUI := d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveUI(w, r, u)
		if !ok {
			return
		}
		if !d.CheckKubeUI(w) {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		deployID := r.PostFormValue("deploy_id")
		if !d.ValidDeployID(deployID) {
			http.Error(w, "invalid deploy_id", http.StatusBadRequest)
			return
		}
		env, ok := d.ResolveUIEnv(w, res.Project, res.App)
		if !ok {
			return
		}
		if _, err := d.Service.Rollback(r.Context(), res.Project, env, res.App, u.ID, deployID); err != nil {
			var missing *services.ImageMissingError
			var regErr *services.RegistryCheckError
			switch {
			case errors.Is(err, services.ErrAppEjected):
				http.Error(w, err.Error(), http.StatusConflict)
			case errors.Is(err, services.ErrNotFound):
				http.Error(w, "no such deployment for this app", http.StatusNotFound)
			case errors.Is(err, services.ErrNoRollbackTarget):
				http.Error(w, services.ErrNoRollbackTarget.Error(), http.StatusConflict)
			case errors.As(err, &missing):
				http.Error(w, missing.Error(), http.StatusConflict)
			case errors.As(err, &regErr):
				http.Error(w, "could not verify image in registry", http.StatusServiceUnavailable)
			default:
				log.Printf("ui rollback: %v", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
			return
		}
		d.Flash(w, "ok", "rollback started")
		d.RedirectUI(w, r, res.Project, res.App)
	})
	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/rollback", rollbackUI)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

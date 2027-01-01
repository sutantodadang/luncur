// Package routers registers app webhook management and trigger routes.
package routers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/webhooks/repositories"
	"github.com/sutantodadang/luncur/internal/webhooks/services"
)

const maxBody = 1 << 20

type Resolved struct {
	Project repositories.Project
	App     repositories.App
}

type Dependencies struct {
	Service         services.Service
	Authed          func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage          func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveWrite    func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool)
	ResolveRead     func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool)
	ResolveUI       func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool)
	RenderEnable    func(w http.ResponseWriter, r *http.Request, u store.User, p repositories.Project, a repositories.App, secret string)
	RedirectDisable func(w http.ResponseWriter, r *http.Request, p repositories.Project, a repositories.App)
	Flash           func(http.ResponseWriter, string, string)
}

func Unauthorized(w http.ResponseWriter) {
	writeError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	enable := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveWrite(w, r, u)
		if !ok {
			return
		}
		if res.App.Ejected {
			writeError(w, http.StatusConflict, "app_ejected", services.ErrAppEjected.Error())
			return
		}
		secretHex, err := d.Service.Enable(r.Context(), res.App)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrNotGitApp):
				writeError(w, http.StatusBadRequest, "bad_request", services.ErrNotGitApp.Error())
			case errors.Is(err, services.ErrSealerUnavailable):
				writeError(w, http.StatusServiceUnavailable, "sealer_unavailable", services.ErrSealerUnavailable.Error())
			default:
				log.Printf("enable webhook: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": true, "path": d.Service.Path(res.Project.Name, res.App.Name), "secret": secretHex,
		})
	})
	mux.HandleFunc("POST /v1/projects/{project}/apps/{app}/webhook", enable)
	mux.HandleFunc("POST /v1/projects/{project}/envs/{env}/apps/{app}/webhook", enable)

	disable := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveWrite(w, r, u)
		if !ok {
			return
		}
		if res.App.Ejected {
			writeError(w, http.StatusConflict, "app_ejected", services.ErrAppEjected.Error())
			return
		}
		if err := d.Service.Disable(r.Context(), res.App); err != nil {
			log.Printf("disable webhook: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
	})
	mux.HandleFunc("DELETE /v1/projects/{project}/apps/{app}/webhook", disable)
	mux.HandleFunc("DELETE /v1/projects/{project}/envs/{env}/apps/{app}/webhook", disable)

	show := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveRead(w, r, u)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": d.Service.Show(res.App), "path": d.Service.Path(res.Project.Name, res.App.Name),
		})
	})
	mux.HandleFunc("GET /v1/projects/{project}/apps/{app}/webhook", show)
	mux.HandleFunc("GET /v1/projects/{project}/envs/{env}/apps/{app}/webhook", show)

	mux.HandleFunc("POST /hooks/apps/{project}/{app}", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			Unauthorized(w)
			return
		}
		out, err := d.Service.Trigger(r.Context(), r.PathValue("project"), r.PathValue("app"), r.Pattern, r.Header, body)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrUnauthorized):
				Unauthorized(w)
			case errors.Is(err, services.ErrBadRequest):
				writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			case errors.Is(err, services.ErrAppEjected):
				writeError(w, http.StatusConflict, "app_ejected", services.ErrAppEjected.Error())
			case errors.Is(err, services.ErrKubeUnavailable):
				writeError(w, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured")
			case errors.Is(err, services.ErrBuildUnavailable):
				writeError(w, http.StatusServiceUnavailable, "build_unavailable", "server has no data directory configured")
			default:
				log.Printf("webhook deploy: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}
		switch out.Kind {
		case "duplicate":
			writeJSON(w, http.StatusOK, map[string]any{"duplicate": true})
		case "pong":
			writeJSON(w, http.StatusOK, map[string]any{"pong": true})
		case "skipped_event":
			writeJSON(w, http.StatusOK, map[string]any{"skipped": "event"})
		case "skipped_branch":
			writeJSON(w, http.StatusOK, map[string]any{"skipped": "branch"})
		case "in_progress":
			writeJSON(w, http.StatusAccepted, map[string]any{"deployment_id": out.DeploymentID, "skipped": "in_progress"})
		default:
			writeJSON(w, http.StatusAccepted, map[string]any{"deployment_id": out.DeploymentID})
		}
	})

	enableUI := d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveUI(w, r, u)
		if !ok {
			return
		}
		if res.App.Ejected {
			http.Error(w, services.ErrAppEjected.Error(), http.StatusConflict)
			return
		}
		secretHex, err := d.Service.Enable(r.Context(), res.App)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrNotGitApp):
				http.Error(w, services.ErrNotGitApp.Error(), http.StatusBadRequest)
			case errors.Is(err, services.ErrSealerUnavailable):
				http.Error(w, services.ErrSealerUnavailable.Error(), http.StatusServiceUnavailable)
			default:
				log.Printf("ui enable webhook: %v", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
			return
		}
		d.RenderEnable(w, r, u, res.Project, res.App, secretHex)
	})
	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/webhook", enableUI)

	disableUI := d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveUI(w, r, u)
		if !ok {
			return
		}
		if res.App.Ejected {
			http.Error(w, services.ErrAppEjected.Error(), http.StatusConflict)
			return
		}
		if err := d.Service.Disable(r.Context(), res.App); err != nil {
			log.Printf("ui disable webhook: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "webhook disabled")
		d.RedirectDisable(w, r, res.Project, res.App)
	})
	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/webhook/disable", disableUI)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

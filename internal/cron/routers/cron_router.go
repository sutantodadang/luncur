// Package routers registers cron app control API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/cron/repositories"
	"github.com/sutantodadang/luncur/internal/cron/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type UIResolved struct {
	App      repositories.App
	Redirect func(http.ResponseWriter, *http.Request)
}

type Dependencies struct {
	Service      services.CronService
	Authed       func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage       func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveWrite func(http.ResponseWriter, *http.Request, store.User) (repositories.App, bool)
	ResolveRead  func(http.ResponseWriter, *http.Request, store.User) (repositories.App, bool)
	ResolveUI    func(http.ResponseWriter, *http.Request, store.User) (UIResolved, bool)
	Flash        func(http.ResponseWriter, string, string)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	apiControl := func(suspend bool) func(http.ResponseWriter, *http.Request, store.User) {
		return func(w http.ResponseWriter, r *http.Request, u store.User) {
			app, ok := d.ResolveWrite(w, r, u)
			if !ok {
				return
			}
			if app.Kind != "cron" {
				writeError(w, http.StatusBadRequest, "kind_mismatch", "this action is only valid for cron apps")
				return
			}
			if app.Ejected {
				writeError(w, http.StatusConflict, "app_ejected", "app is ejected from luncur management")
				return
			}
			if err := d.Service.SetSuspended(r.Context(), app, suspend); err != nil {
				log.Printf("cron suspend %s: %v", app.Name, err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"suspended": suspend})
		}
	}
	mux.HandleFunc("POST /v1/projects/{project}/apps/{app}/pause", d.Authed(apiControl(true)))
	mux.HandleFunc("POST /v1/projects/{project}/envs/{env}/apps/{app}/pause", d.Authed(apiControl(true)))
	mux.HandleFunc("POST /v1/projects/{project}/apps/{app}/resume", d.Authed(apiControl(false)))
	mux.HandleFunc("POST /v1/projects/{project}/envs/{env}/apps/{app}/resume", d.Authed(apiControl(false)))

	triggerAPI := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		app, ok := d.ResolveWrite(w, r, u)
		if !ok {
			return
		}
		if app.Kind != "cron" {
			writeError(w, http.StatusBadRequest, "kind_mismatch", "this action is only valid for cron apps")
			return
		}
		if app.Ejected {
			writeError(w, http.StatusConflict, "app_ejected", "app is ejected from luncur management")
			return
		}
		job, err := d.Service.Trigger(r.Context(), app)
		if errors.Is(err, services.ErrKubeUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured")
			return
		}
		if errors.Is(err, services.ErrNotDeployed) {
			writeError(w, http.StatusConflict, "not_deployed", services.ErrNotDeployed.Error())
			return
		}
		if err != nil {
			log.Printf("trigger cron %s: %v", app.Name, err)
			writeError(w, http.StatusBadGateway, "trigger_failed", "could not start run")
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
	})
	mux.HandleFunc("POST /v1/projects/{project}/apps/{app}/trigger", triggerAPI)
	mux.HandleFunc("POST /v1/projects/{project}/envs/{env}/apps/{app}/trigger", triggerAPI)

	runsAPI := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		app, ok := d.ResolveRead(w, r, u)
		if !ok {
			return
		}
		if app.Kind != "cron" {
			writeError(w, http.StatusBadRequest, "kind_mismatch", "this action is only valid for cron apps")
			return
		}
		runs, err := d.Service.Runs(r.Context(), app)
		if errors.Is(err, services.ErrKubeUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured")
			return
		}
		if err != nil {
			log.Printf("cron runs %s: %v", app.Name, err)
			writeError(w, http.StatusBadGateway, "kube_error", "could not list runs")
			return
		}
		writeJSON(w, http.StatusOK, runs)
	})
	mux.HandleFunc("GET /v1/projects/{project}/apps/{app}/cron-runs", runsAPI)
	mux.HandleFunc("GET /v1/projects/{project}/envs/{env}/apps/{app}/cron-runs", runsAPI)

	uiControl := func(action string) func(http.ResponseWriter, *http.Request, store.User) {
		return func(w http.ResponseWriter, r *http.Request, u store.User) {
			res, ok := d.ResolveUI(w, r, u)
			if !ok {
				return
			}
			app := res.App
			if app.Kind != "cron" {
				http.Error(w, "this action is only valid for cron apps", http.StatusBadRequest)
				return
			}
			if app.Ejected {
				http.Error(w, "app is ejected from luncur management", http.StatusConflict)
				return
			}
			switch action {
			case "pause", "resume":
				suspend := action == "pause"
				if err := d.Service.SetSuspended(r.Context(), app, suspend); err != nil {
					log.Printf("ui %s cron %s: %v", action, app.Name, err)
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				msg := "cron paused"
				if !suspend {
					msg = "cron resumed"
				}
				d.Flash(w, "ok", msg)
				res.Redirect(w, r)
			case "trigger":
				_, err := d.Service.Trigger(r.Context(), app)
				if errors.Is(err, services.ErrKubeUnavailable) {
					http.Error(w, "kubernetes is not configured", http.StatusServiceUnavailable)
					return
				}
				if errors.Is(err, services.ErrNotDeployed) {
					d.Flash(w, "err", "app not deployed yet")
					res.Redirect(w, r)
					return
				}
				if err != nil {
					log.Printf("ui trigger cron %s: %v", app.Name, err)
					d.Flash(w, "err", "could not start run")
					res.Redirect(w, r)
					return
				}
				d.Flash(w, "ok", "run started")
				res.Redirect(w, r)
			}
		}
	}
	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/pause", d.UIPage(uiControl("pause")))
	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/resume", d.UIPage(uiControl("resume")))
	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/run-now", d.UIPage(uiControl("trigger")))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

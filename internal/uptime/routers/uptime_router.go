// Package routers registers uptime check and incident API/UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/uptime/repositories"
	"github.com/sutantodadang/luncur/internal/uptime/services"
)

type ResolvedApp struct {
	Project     repositories.Project
	Environment repositories.Environment
	App         repositories.App
}

type Dependencies struct {
	Service             services.Service
	Authed              func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage              func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveEnvRead      func(http.ResponseWriter, *http.Request, store.User) (ResolvedApp, bool)
	ResolveEnvWrite     func(http.ResponseWriter, *http.Request, store.User) (ResolvedApp, bool)
	ResolveProjectRead  func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	ResolveProjectWrite func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	ResolveUIApp        func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, repositories.App, bool)
	ResolveUIProject    func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	Flash               func(http.ResponseWriter, string, string)
	RedirectAppUI       func(http.ResponseWriter, *http.Request, repositories.Project, repositories.App)
	RedirectProjectUI   func(http.ResponseWriter, *http.Request, repositories.Project)
	InvalidateStatus    func()
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	getUptime := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveEnvRead(w, r, u)
		if !ok {
			return
		}
		v, err := d.Service.View(r.Context(), res.Project, res.Environment, res.App, 90)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("GET /v1/projects/{project}/apps/{app}/uptime", getUptime)
	mux.HandleFunc("GET /v1/projects/{project}/envs/{env}/apps/{app}/uptime", getUptime)

	putUptime := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.ResolveEnvWrite(w, r, u)
		if !ok {
			return
		}
		var req struct {
			Enabled  *bool   `json:"enabled"`
			External *bool   `json:"external"`
			Path     *string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if err := d.Service.Set(r.Context(), res.App, req.Enabled, req.External, req.Path); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		v, _ := d.Service.View(r.Context(), res.Project, res.Environment, res.App, 90)
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("PUT /v1/projects/{project}/apps/{app}/uptime", putUptime)
	mux.HandleFunc("PUT /v1/projects/{project}/envs/{env}/apps/{app}/uptime", putUptime)

	mux.HandleFunc("GET /v1/projects/{project}/incidents", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectRead(w, r, u)
		if !ok {
			return
		}
		list, err := d.Service.ListIncidents(r.Context(), p.ID, 50)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"incidents": list})
	}))

	mux.HandleFunc("POST /v1/projects/{project}/incidents", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		var req struct {
			Title string `json:"title"`
			App   string `json:"app"`
			Body  string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		in, err := d.Service.OpenIncident(r.Context(), p, req.Title, req.App, req.Body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, in)
	}))

	mux.HandleFunc("POST /v1/projects/{project}/incidents/{id}/updates", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		in, ok := projectIncident(w, r, p, d.Service)
		if !ok {
			return
		}
		var req struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if err := d.Service.AddIncidentUpdate(r.Context(), in.ID, req.Body); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		in, _ = d.Service.GetIncident(r.Context(), in.ID)
		writeJSON(w, http.StatusOK, in)
	}))

	mux.HandleFunc("POST /v1/projects/{project}/incidents/{id}/resolve", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		in, ok := projectIncident(w, r, p, d.Service)
		if !ok {
			return
		}
		if err := d.Service.ResolveIncident(r.Context(), in.ID); err != nil {
			writeError(w, http.StatusConflict, "conflict", err.Error())
			return
		}
		in, _ = d.Service.GetIncident(r.Context(), in.ID)
		writeJSON(w, http.StatusOK, in)
	}))

	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/uptime", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, a, ok := d.ResolveUIApp(w, r, u)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		enabled := r.PostFormValue("enabled") != ""
		external := r.PostFormValue("external") != ""
		path := r.PostFormValue("path")
		if err := d.Service.Set(r.Context(), a, &enabled, &external, &path); err != nil {
			d.Flash(w, "err", err.Error())
		} else {
			d.Flash(w, "ok", "uptime check saved")
		}
		d.RedirectAppUI(w, r, p, a)
	}))

	mux.HandleFunc("POST /ui/projects/{project}/incidents", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveUIProject(w, r, u)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		var err error
		switch r.PostFormValue("action") {
		case "open":
			_, err = d.Service.OpenIncident(r.Context(), p, r.PostFormValue("title"), r.PostFormValue("app"), r.PostFormValue("body"))
		case "note", "resolve":
			id, perr := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
			if perr != nil {
				err = services.ErrNotFound
				break
			}
			in, gerr := d.Service.GetProjectIncident(r.Context(), p.ID, id)
			if gerr != nil {
				err = gerr
				break
			}
			if r.PostFormValue("action") == "note" {
				err = d.Service.AddIncidentUpdate(r.Context(), in.ID, r.PostFormValue("body"))
			} else {
				err = d.Service.ResolveIncident(r.Context(), in.ID)
			}
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
			return
		}
		if err != nil {
			d.Flash(w, "err", err.Error())
		} else {
			d.Flash(w, "ok", "incident saved")
			if d.InvalidateStatus != nil {
				d.InvalidateStatus()
			}
		}
		d.RedirectProjectUI(w, r, p)
	}))
}

func projectIncident(w http.ResponseWriter, r *http.Request, p repositories.Project, svc services.Service) (repositories.Incident, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid incident id")
		return repositories.Incident{}, false
	}
	in, err := svc.GetProjectIncident(r.Context(), p.ID, id)
	if errors.Is(err, services.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such incident")
		return repositories.Incident{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return repositories.Incident{}, false
	}
	return in, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

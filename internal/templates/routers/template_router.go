// Package routers registers template gallery and install API/UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/templates"
	"github.com/sutantodadang/luncur/internal/templates/repositories"
	"github.com/sutantodadang/luncur/internal/templates/services"
)

type Resolved struct {
	Project     repositories.Project
	Environment repositories.Environment
}

type Dependencies struct {
	Service     services.TemplateService
	Authed      func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage      func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveAPI  func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool)
	ResolveUI   func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool)
	CheckKube   func(http.ResponseWriter) bool
	CheckKubeUI func(http.ResponseWriter) bool
	Flash       func(http.ResponseWriter, string, string)
}

func templateJSON(t templates.Template) map[string]any {
	addons := make([]string, 0, len(t.Addons))
	for _, a := range t.Addons {
		addons = append(addons, a.Type)
	}
	return map[string]any{"name": t.Name, "title": t.Title, "description": t.Description, "category": t.Category,
		"image": t.App.Image, "addons": addons, "volumes": len(t.Volumes)}
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("GET /v1/templates", d.Authed(func(w http.ResponseWriter, _ *http.Request, _ store.User) {
		all := d.Service.List()
		out := make([]map[string]any, 0, len(all))
		for _, t := range all {
			out = append(out, templateJSON(t))
		}
		writeJSON(w, http.StatusOK, map[string]any{"templates": out})
	}))

	installAPI := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		resolved, ok := d.ResolveAPI(w, r, u)
		if !ok {
			return
		}
		if !d.CheckKube(w) {
			return
		}
		tpl, ok := templates.Find(r.PathValue("name"))
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "no such template")
			return
		}
		var req struct {
			AppName string            `json:"app_name"`
			Env     map[string]string `json:"env"`
		}
		if r.ContentLength > 0 {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
				return
			}
		}
		res, err := d.Service.Install(r.Context(), resolved.Project, resolved.Environment, repositories.User{ID: u.ID}, tpl, req.AppName, req.Env)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, services.ErrAppExists) {
				code = http.StatusConflict
			}
			writeJSON(w, code, res)
			return
		}
		writeJSON(w, http.StatusAccepted, res)
	})
	mux.HandleFunc("POST /v1/projects/{project}/templates/{name}/install", installAPI)
	mux.HandleFunc("POST /v1/projects/{project}/envs/{env}/templates/{name}/install", installAPI)

	installUI := d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		resolved, ok := d.ResolveUI(w, r, u)
		if !ok {
			return
		}
		if !d.CheckKubeUI(w) {
			return
		}
		tpl, found := templates.Find(r.PathValue("name"))
		if !found {
			http.Error(w, "no such template", http.StatusNotFound)
			return
		}
		res, err := d.Service.Install(r.Context(), resolved.Project, resolved.Environment, repositories.User{ID: u.ID}, tpl, r.PostFormValue("app_name"), nil)
		if err != nil {
			d.Flash(w, "err", res.Error)
			http.Redirect(w, r, "/ui/projects/"+resolved.Project.Name, http.StatusSeeOther)
			return
		}
		d.Flash(w, "ok", fmt.Sprintf("%s installed - deploying #%d once its addons are ready", res.App, res.Seq))
		path := "/ui/projects/" + resolved.Project.Name + "/apps/" + res.App
		if resolved.Environment.Name != resolved.Project.DefaultEnv {
			path = "/ui/projects/" + resolved.Project.Name + "/envs/" + resolved.Environment.Name + "/apps/" + res.App
		}
		http.Redirect(w, r, path, http.StatusSeeOther)
	})
	mux.HandleFunc("POST /ui/projects/{project}/templates/{name}", installUI)
	mux.HandleFunc("POST /ui/projects/{project}/envs/{env}/templates/{name}", installUI)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

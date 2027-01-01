// Package routers registers custom-domain API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"

	"github.com/sutantodadang/luncur/internal/domains/services"
	"github.com/sutantodadang/luncur/internal/store"
)

const envRoutePrefix = "/v1/projects/{project}/"

type Dependencies struct {
	Service               services.Service
	Authed                func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage                func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveEnvRead        func(http.ResponseWriter, *http.Request, store.User) (store.Project, store.Environment, bool)
	ResolveEnvWrite       func(http.ResponseWriter, *http.Request, store.User) (store.Project, store.Environment, bool)
	ResolveApp            func(http.ResponseWriter, store.Project, store.Environment, string) (store.App, bool)
	RefuseEjected         func(http.ResponseWriter, store.App) bool
	ResolveUIProjectWrite func(http.ResponseWriter, *http.Request, store.User) (store.Project, bool)
	ResolveUIApp          func(http.ResponseWriter, *http.Request, store.Project) (store.App, bool)
	ResolveUIAppEnv       func(http.ResponseWriter, store.App) (store.Environment, bool)
	Flash                 func(http.ResponseWriter, string, string)
	RedirectApp           func(http.ResponseWriter, *http.Request, store.Project, store.App)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	addAPI := func(method, path string, h http.HandlerFunc) {
		mux.HandleFunc(method+" "+path, h)
		rest := path[len(envRoutePrefix):]
		mux.HandleFunc(method+" "+envRoutePrefix+"envs/{env}/"+rest, h)
	}

	addAPI("POST", "/v1/projects/{project}/apps/{app}/domains", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, env, ok := d.ResolveEnvWrite(w, r, u)
		if !ok {
			return
		}
		a, ok := d.ResolveApp(w, p, env, r.PathValue("app"))
		if !ok {
			return
		}
		var req struct {
			Hostname string `json:"hostname"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		domain, warning, err := d.Service.AddDomain(r.Context(), p, env, a, req.Hostname)
		if err != nil {
			var ke *services.KindMismatchError
			switch {
			case errors.Is(err, services.ErrAppEjected):
				writeError(w, http.StatusConflict, "app_ejected", services.ErrAppEjected.Error())
			case errors.As(err, &ke):
				writeError(w, http.StatusBadRequest, "kind_mismatch", ke.Error())
			default:
				writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			}
			return
		}
		writeJSON(w, http.StatusCreated, services.DomainJSON(domain, warning))
	}))

	addAPI("GET", "/v1/projects/{project}/apps/{app}/domains", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, env, ok := d.ResolveEnvRead(w, r, u)
		if !ok {
			return
		}
		a, ok := d.ResolveApp(w, p, env, r.PathValue("app"))
		if !ok {
			return
		}
		list, err := d.Service.ListDomains(r.Context(), a)
		if err != nil {
			log.Printf("list domains: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		out := make([]map[string]any, 0, len(list))
		for _, d := range list {
			out = append(out, services.DomainJSON(d, ""))
		}
		writeJSON(w, http.StatusOK, out)
	}))

	addAPI("DELETE", "/v1/projects/{project}/apps/{app}/domains/{hostname}", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, env, ok := d.ResolveEnvWrite(w, r, u)
		if !ok {
			return
		}
		a, ok := d.ResolveApp(w, p, env, r.PathValue("app"))
		if !ok {
			return
		}
		if d.RefuseEjected(w, a) {
			return
		}
		if err := d.Service.DeleteDomain(r.Context(), p, env, a, r.PathValue("hostname")); errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no such domain")
			return
		} else if err != nil {
			log.Printf("delete domain: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	addAPI("POST", "/v1/projects/{project}/apps/{app}/domains/{hostname}/retry", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, env, ok := d.ResolveEnvWrite(w, r, u)
		if !ok {
			return
		}
		a, ok := d.ResolveApp(w, p, env, r.PathValue("app"))
		if !ok {
			return
		}
		if d.RefuseEjected(w, a) {
			return
		}
		if d.Service.CertProviderName() != "builtin" {
			writeError(w, http.StatusConflict, "wrong_provider", "cert retry only applies to the builtin provider")
			return
		}
		if err := d.Service.RetryDomain(r.Context(), p, env, a, r.PathValue("hostname")); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "no such domain")
				return
			}
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))

	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/domains", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveUIProjectWrite(w, r, u)
		if !ok {
			return
		}
		a, ok := d.ResolveUIApp(w, r, p)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		env, ok := d.ResolveUIAppEnv(w, a)
		if !ok {
			return
		}
		_, warning, err := d.Service.AddDomain(r.Context(), p, env, a, r.PostFormValue("hostname"))
		if err != nil {
			if errors.Is(err, services.ErrAppEjected) {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if warning != "" {
			d.Flash(w, "ok", "domain added")
			http.Redirect(w, r, "/ui/projects/"+p.Name+"/apps/"+a.Name+"?warn="+url.QueryEscape(warning)+"&tab=wire", http.StatusSeeOther)
			return
		}
		d.Flash(w, "ok", "domain added")
		d.RedirectApp(w, r, p, a)
	}))

	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/domains/delete", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveUIProjectWrite(w, r, u)
		if !ok {
			return
		}
		a, ok := d.ResolveUIApp(w, r, p)
		if !ok {
			return
		}
		if a.Ejected {
			http.Error(w, services.ErrAppEjected.Error(), http.StatusConflict)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		env, ok := d.ResolveUIAppEnv(w, a)
		if !ok {
			return
		}
		if err := d.Service.DeleteDomain(r.Context(), p, env, a, r.PostFormValue("hostname")); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.Error(w, "no such domain", http.StatusNotFound)
				return
			}
			log.Printf("ui delete domain: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "domain removed")
		d.RedirectApp(w, r, p, a)
	}))

	mux.HandleFunc("POST /ui/projects/{project}/apps/{app}/domains/retry", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveUIProjectWrite(w, r, u)
		if !ok {
			return
		}
		a, ok := d.ResolveUIApp(w, r, p)
		if !ok {
			return
		}
		if d.RefuseEjected(w, a) {
			return
		}
		if d.Service.CertProviderName() != "builtin" {
			http.Error(w, "cert retry only applies to the builtin provider", http.StatusConflict)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		env, ok := d.ResolveUIAppEnv(w, a)
		if !ok {
			return
		}
		if err := d.Service.RetryDomain(r.Context(), p, env, a, r.PostFormValue("hostname")); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.Error(w, "no such domain", http.StatusNotFound)
				return
			}
			log.Printf("ui domain retry: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "domain retry started")
		d.RedirectApp(w, r, p, a)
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

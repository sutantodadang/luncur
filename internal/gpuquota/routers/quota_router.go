// Package routers registers project quota API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"

	"github.com/sutantodadang/luncur/internal/gpuquota/repositories"
	"github.com/sutantodadang/luncur/internal/gpuquota/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service          services.Service
	AdminOnly        func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage           func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveProject   func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	UIAdmin          func(http.ResponseWriter, store.User) bool
	ResolveUIProject func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	Flash            func(http.ResponseWriter, string, string)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("PUT /v1/projects/{project}/gpu-quota", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProject(w, r, u)
		if !ok {
			return
		}
		var req struct {
			Quota int64 `json:"quota"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if err := d.Service.SetGPUQuota(r.Context(), p, req.Quota); err != nil {
			var ke *services.KubeError
			if errors.As(err, &ke) {
				log.Printf("apply gpu quota %s: %v", p.Name, err)
				writeError(w, http.StatusBadGateway, "kube_error", "quota stored but cluster apply failed: "+ke.Error())
				return
			}
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"project": p.Name, "gpu_quota": req.Quota})
	}))

	mux.HandleFunc("PUT /v1/projects/{project}/quota", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProject(w, r, u)
		if !ok {
			return
		}
		var req struct {
			CPUMilli int64 `json:"cpu_milli"`
			MemoryMB int64 `json:"memory_mb"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if err := d.Service.SetProjectQuota(r.Context(), p, req.CPUMilli, req.MemoryMB); err != nil {
			var ke *services.KubeError
			if errors.As(err, &ke) {
				log.Printf("apply project quota %s: %v", p.Name, err)
				writeError(w, http.StatusBadGateway, "kube_error", "quota stored but cluster apply failed: "+ke.Error())
				return
			}
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"project": p.Name, "cpu_milli": req.CPUMilli, "memory_mb": req.MemoryMB})
	}))

	mux.HandleFunc("POST /ui/projects/{project}/gpu-quota", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		p, ok := d.ResolveUIProject(w, r, u)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		n, err := strconv.ParseInt(r.PostFormValue("quota"), 10, 64)
		if err != nil {
			http.Redirect(w, r, "/ui/projects/"+p.Name+"?err="+url.QueryEscape("invalid gpu quota"), http.StatusSeeOther)
			return
		}
		if err := d.Service.SetGPUQuota(r.Context(), p, n); err != nil {
			http.Redirect(w, r, "/ui/projects/"+p.Name+"?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		d.Flash(w, "ok", "gpu quota updated")
		http.Redirect(w, r, "/ui/projects/"+p.Name, http.StatusSeeOther)
	}))

	mux.HandleFunc("POST /ui/projects/{project}/quota", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		p, ok := d.ResolveUIProject(w, r, u)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		parseOr0 := func(v string) (int64, error) {
			if v == "" {
				return 0, nil
			}
			return strconv.ParseInt(v, 10, 64)
		}
		cpu, err := parseOr0(r.PostFormValue("cpu"))
		if err != nil {
			http.Redirect(w, r, "/ui/projects/"+p.Name+"?err="+url.QueryEscape("invalid cpu quota"), http.StatusSeeOther)
			return
		}
		mem, err := parseOr0(r.PostFormValue("memory"))
		if err != nil {
			http.Redirect(w, r, "/ui/projects/"+p.Name+"?err="+url.QueryEscape("invalid memory quota"), http.StatusSeeOther)
			return
		}
		if err := d.Service.SetProjectQuota(r.Context(), p, cpu, mem); err != nil {
			http.Redirect(w, r, "/ui/projects/"+p.Name+"?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		d.Flash(w, "ok", "quota saved")
		http.Redirect(w, r, "/ui/projects/"+p.Name, http.StatusSeeOther)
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

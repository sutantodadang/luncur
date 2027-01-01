// Package routers registers public status page and management routes.
package routers

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/sutantodadang/luncur/internal/statuspages/repositories"
	"github.com/sutantodadang/luncur/internal/statuspages/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service             services.StatusPageService
	Authed              func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveProject      func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	ResolveProjectWrite func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	StatusLimited       func(http.HandlerFunc) http.HandlerFunc
	RenderPublic        func(http.ResponseWriter, *http.Request, services.PublicStatus, string)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("GET /v1/projects/{project}/status-page", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProject(w, r, u)
		if !ok {
			return
		}
		sp, err := d.Service.Get(r.Context(), p.ID)
		if errors.Is(err, services.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": sp.Enabled, "slug": sp.Slug, "title": sp.Title, "apps": sp.Apps, "path": "/status/" + sp.Slug})
	}))
	mux.HandleFunc("PUT /v1/projects/{project}/status-page", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		var req struct {
			Slug    string   `json:"slug"`
			Title   string   `json:"title"`
			Apps    []string `json:"apps"`
			Enabled *bool    `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		sp, err := d.Service.Set(r.Context(), p, req.Slug, req.Title, req.Apps, enabled)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, services.ErrSlugTaken) {
				code = http.StatusConflict
			}
			writeError(w, code, "bad_request", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": sp.Enabled, "slug": sp.Slug, "title": sp.Title, "apps": sp.Apps, "path": "/status/" + sp.Slug})
	}))
	mux.HandleFunc("DELETE /v1/projects/{project}/status-page", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		if err := d.Service.Delete(r.Context(), p.ID); err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
	}))
	mux.HandleFunc("GET /status/{slug}", d.StatusLimited(func(w http.ResponseWriter, r *http.Request) {
		slug := r.PathValue("slug")
		if rest, ok := strings.CutSuffix(slug, ".json"); ok {
			v, err := d.Service.PublicView(r.Context(), rest)
			if err != nil {
				writeError(w, http.StatusNotFound, "not_found", "no such status page")
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=30")
			w.Header().Set("Access-Control-Allow-Origin", "*")
			writeJSON(w, http.StatusOK, v)
			return
		}
		v, err := d.Service.PublicView(r.Context(), slug)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=30")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		d.RenderPublic(w, r, v, slug)
	}))
	mux.HandleFunc("GET /status/{slug}/badge.svg", d.StatusLimited(func(w http.ResponseWriter, r *http.Request) {
		v, err := d.Service.PublicView(r.Context(), r.PathValue("slug"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		label, color := "operational", "#1fa55c"
		switch v.Overall {
		case "degraded":
			label, color = "degraded", "#b87a00"
		case "down":
			label, color = "down", "#d93336"
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "public, max-age=60")
		lw, rw := 46, 8+7*len(label)
		fmt.Fprintf(w, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="status: %s">`+
			`<rect width="%d" height="20" fill="#26262b"/><rect x="%d" width="%d" height="20" fill="%s"/>`+
			`<g fill="#fff" font-family="IBM Plex Mono,monospace" font-size="11"><text x="6" y="14">status</text><text x="%d" y="14">%s</text></g></svg>`,
			lw+rw, html.EscapeString(label), lw, lw, rw, color, lw+4, html.EscapeString(label))
	}))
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

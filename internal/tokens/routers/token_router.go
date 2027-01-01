// Package routers registers token API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/tokens/services"
)

// Dependencies supplies server auth, session, render and flash adapters.
type Dependencies struct {
	Service    services.TokenService
	Authed     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	RenderPage func(http.ResponseWriter, *http.Request, string, any)
	CSRF       func(http.ResponseWriter, *http.Request) string
	Flash      func(http.ResponseWriter, string, string)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("GET /v1/tokens", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if d.Service == nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		list, err := d.Service.List(r.Context(), u.ID)
		if err != nil {
			log.Printf("list tokens: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		out := make([]map[string]any, 0, len(list))
		for _, t := range list {
			out = append(out, map[string]any{
				"id": t.ID, "name": t.Name, "created_at": t.CreatedAt,
				"last_used_at": t.LastUsedAt, "expires_at": t.ExpiresAt,
			})
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("DELETE /v1/tokens/{id}", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid token id")
			return
		}
		if d.Service == nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		if err := d.Service.Revoke(r.Context(), u.ID, id); errors.Is(err, services.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no such token")
			return
		} else if err != nil {
			log.Printf("revoke token: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /ui/tokens", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if d.Service == nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		tokens, err := d.Service.List(r.Context(), u.ID)
		if err != nil {
			log.Printf("ui tokens: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.RenderPage(w, r, "tokens.html", map[string]any{
			"User": u, "Tokens": tokens,
			"CSRF": d.CSRF(w, r), "IsAdmin": u.Role == "admin",
		})
	}))
	mux.HandleFunc("POST /ui/tokens/revoke", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "invalid token id", http.StatusBadRequest)
			return
		}
		if d.Service == nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if err := d.Service.Revoke(r.Context(), u.ID, id); err != nil && !errors.Is(err, services.ErrNotFound) {
			log.Printf("ui revoke token: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "token revoked")
		http.Redirect(w, r, "/ui/tokens", http.StatusSeeOther)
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

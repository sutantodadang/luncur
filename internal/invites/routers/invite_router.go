// Package routers registers invite API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/sutantodadang/luncur/internal/invites/repositories"
	"github.com/sutantodadang/luncur/internal/invites/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service     services.InviteService
	AdminOnly   func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage      func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIAdmin     func(http.ResponseWriter, store.User) bool
	CSRF        func(http.ResponseWriter, *http.Request) string
	Flash       func(http.ResponseWriter, string, string)
	EmailInvite func(*http.Request, string, repositories.Invite) error
}

func inviteJSON(i repositories.Invite) map[string]any {
	return map[string]any{
		"token": i.Token, "role": i.Role, "expires_at": i.ExpiresAt,
		"path": "/ui/register?token=" + i.Token,
		"used": i.UsedBy != 0,
	}
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("POST /v1/invites", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, u store.User) {
		var req struct {
			Role  string `json:"role"`
			Email string `json:"email"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if req.Role == "" {
			req.Role = "member"
		}
		inv, err := d.Service.Create(r.Context(), req.Role, u.ID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		out := inviteJSON(inv)
		if req.Email != "" {
			if d.EmailInvite == nil {
				out["emailed"] = false
				out["warning"] = "email not sent: mailer unavailable"
			} else if err := d.EmailInvite(r, req.Email, inv); err != nil {
				log.Printf("invite email to %s: %v", req.Email, err)
				out["emailed"] = false
				out["warning"] = "email not sent: " + err.Error()
			} else {
				out["emailed"] = true
			}
		}
		writeJSON(w, http.StatusCreated, out)
	}))
	mux.HandleFunc("GET /v1/invites", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		list, err := d.Service.List(r.Context())
		if err != nil {
			log.Printf("list invites: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		out := make([]map[string]any, 0, len(list))
		for _, i := range list {
			out = append(out, inviteJSON(i))
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("DELETE /v1/invites/{token}", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		if err := d.Service.Revoke(r.Context(), r.PathValue("token")); errors.Is(err, services.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no such invite")
			return
		} else if err != nil {
			log.Printf("revoke invite: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /ui/users/invite", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		role := r.PostFormValue("role")
		if role == "" {
			role = "member"
		}
		inv, err := d.Service.Create(r.Context(), role, u.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		dest := "/ui/users"
		if email := strings.TrimSpace(r.PostFormValue("email")); email != "" {
			if d.EmailInvite == nil {
				dest += "?mail=failed"
			} else if err := d.EmailInvite(r, email, inv); err != nil {
				log.Printf("ui invite email to %s: %v", email, err)
				dest += "?mail=failed"
			} else {
				dest += "?mail=sent"
			}
		}
		d.Flash(w, "ok", "invite created")
		http.Redirect(w, r, dest, http.StatusSeeOther)
	}))
	mux.HandleFunc("POST /ui/users/invite/revoke", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		if err := d.Service.Revoke(r.Context(), r.PostFormValue("token")); err != nil && !errors.Is(err, services.ErrNotFound) {
			log.Printf("ui revoke invite: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "invite revoked")
		http.Redirect(w, r, "/ui/users", http.StatusSeeOther)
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

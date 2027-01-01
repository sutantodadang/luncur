// Package routers registers user management API and UI routes.
package routers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/users/services"
)

type InviteRow struct {
	Token     string
	Role      string
	ExpiresAt string
	Used      bool
}

type Dependencies struct {
	Service     services.Service
	Authed      func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	AdminOnly   func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage      func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIAdmin     func(http.ResponseWriter, store.User) bool
	ListInvites func(ctx context.Context) ([]InviteRow, error)
	RenderPage  func(w http.ResponseWriter, r *http.Request, name string, data any)
	CSRF        func(w http.ResponseWriter, r *http.Request) string
	Flash       func(http.ResponseWriter, string, string)
}

func userJSON(u store.User) map[string]any {
	return map[string]any{"id": u.ID, "email": u.Email, "role": u.Role}
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("GET /v1/me", d.Authed(func(w http.ResponseWriter, _ *http.Request, u store.User) {
		writeJSON(w, http.StatusOK, userJSON(u))
	}))

	mux.HandleFunc("POST /v1/users", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		var req struct {
			Email    string `json:"email"`
			Password string `json:"password"`
			Role     string `json:"role"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		u, err := d.Service.Create(r.Context(), req.Email, req.Password, req.Role)
		if err != nil {
			if errors.Is(err, services.ErrEmailTaken) {
				writeError(w, http.StatusConflict, "email_taken", "email already exists")
				return
			}
			var ve *services.ValidationError
			if errors.As(err, &ve) {
				writeError(w, http.StatusBadRequest, "bad_request", ve.Error())
				return
			}
			log.Printf("create user: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": u.ID, "email": u.Email, "role": u.Role})
	}))

	mux.HandleFunc("GET /v1/users", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		list, err := d.Service.List(r.Context())
		if err != nil {
			log.Printf("list users: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		out := make([]map[string]any, 0, len(list))
		for _, u := range list {
			out = append(out, map[string]any{
				"id": u.ID, "email": u.Email, "role": u.Role,
				"created_at": u.CreatedAt, "token_count": u.TokenCount,
			})
		}
		writeJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("DELETE /v1/users/{id}", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, u store.User) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid user id")
			return
		}
		if id == u.ID {
			writeError(w, http.StatusBadRequest, "bad_request", "cannot delete yourself")
			return
		}
		if err := d.Service.Delete(r.Context(), id); errors.Is(err, services.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no such user")
			return
		} else if err != nil {
			log.Printf("delete user: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("GET /ui/users", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		users, err := d.Service.List(r.Context())
		if err != nil {
			log.Printf("ui users: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		invites, err := d.ListInvites(r.Context())
		if err != nil {
			log.Printf("ui invites: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		rows := make([]InviteRow, 0, len(invites))
		rows = append(rows, invites...)
		var mailNote string
		switch r.URL.Query().Get("mail") {
		case "sent":
			mailNote = "invite emailed"
		case "failed":
			mailNote = "invite created, but the email failed - copy the link below"
		}
		var pwNote string
		switch r.URL.Query().Get("pw") {
		case "ok":
			pwNote = "password updated"
		case "invalid":
			pwNote = "password must be at least 8 characters"
		case "missing":
			pwNote = "no such user"
		}
		d.RenderPage(w, r, "users.html", map[string]any{
			"User": u, "Users": users, "Invites": rows, "Self": u.ID,
			"CSRF": d.CSRF(w, r), "IsAdmin": u.Role == "admin",
			"MailNote": mailNote, "PwNote": pwNote,
		})
	}))

	mux.HandleFunc("POST /ui/users/delete", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "invalid user id", http.StatusBadRequest)
			return
		}
		if id == u.ID {
			http.Error(w, "cannot delete yourself", http.StatusBadRequest)
			return
		}
		if err := d.Service.Delete(r.Context(), id); err != nil && !errors.Is(err, services.ErrNotFound) {
			log.Printf("ui delete user: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "user deleted")
		http.Redirect(w, r, "/ui/users", http.StatusSeeOther)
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

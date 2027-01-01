// Package routers registers account API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/sutantodadang/luncur/internal/account/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service    services.AccountService
	Authed     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	AdminOnly  func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIAdmin    func(http.ResponseWriter, store.User) bool
	RenderPage func(http.ResponseWriter, *http.Request, string, any)
	CSRF       func(http.ResponseWriter, *http.Request) string
	Flash      func(http.ResponseWriter, string, string)
}

func accountNote(r *http.Request) (note, errMsg string) {
	switch r.URL.Query().Get("ok") {
	case "password":
		note = "password changed"
	case "email":
		note = "email changed - use it on your next login"
	}
	switch r.URL.Query().Get("err") {
	case "wrong":
		errMsg = "current password is incorrect"
	case "invalid":
		errMsg = "invalid input (password min 8 chars, email required)"
	case "taken":
		errMsg = "that email is already in use"
	}
	return note, errMsg
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("PUT /v1/me/password", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		var req struct {
			OldPassword string `json:"old_password"`
			NewPassword string `json:"new_password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if err := d.Service.ChangePassword(r.Context(), u.ID, u.Email, req.OldPassword, req.NewPassword); err != nil {
			var ve *services.ValidationError
			switch {
			case errors.Is(err, services.ErrAuthFailed):
				writeError(w, http.StatusForbidden, "wrong_password", "current password is incorrect")
			case errors.As(err, &ve):
				writeError(w, http.StatusBadRequest, "bad_request", ve.Error())
			default:
				log.Printf("change password: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /v1/me/email", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		var req struct {
			Password string `json:"password"`
			Email    string `json:"email"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		email, err := d.Service.ChangeEmail(r.Context(), u.ID, u.Email, req.Password, req.Email)
		if err != nil {
			var ve *services.ValidationError
			switch {
			case errors.Is(err, services.ErrAuthFailed):
				writeError(w, http.StatusForbidden, "wrong_password", "current password is incorrect")
			case errors.Is(err, services.ErrEmailTaken):
				writeError(w, http.StatusConflict, "email_taken", "email already exists")
			case errors.As(err, &ve):
				writeError(w, http.StatusBadRequest, "bad_request", ve.Error())
			default:
				log.Printf("change email: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"email": email})
	}))
	mux.HandleFunc("PUT /v1/users/{id}/password", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid user id")
			return
		}
		var req struct {
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if err := d.Service.AdminSetPassword(r.Context(), id, req.Password); err != nil {
			var ve *services.ValidationError
			switch {
			case errors.Is(err, services.ErrNotFound):
				writeError(w, http.StatusNotFound, "not_found", "no such user")
			case errors.As(err, &ve):
				writeError(w, http.StatusBadRequest, "bad_request", ve.Error())
			default:
				log.Printf("admin set password: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /ui/account", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		note, errMsg := accountNote(r)
		d.RenderPage(w, r, "account.html", map[string]any{
			"User": u, "CSRF": d.CSRF(w, r), "IsAdmin": u.Role == "admin",
			"Note": note, "Error": errMsg,
		})
	}))
	mux.HandleFunc("POST /ui/account/password", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		err := d.Service.ChangePassword(r.Context(), u.ID, u.Email, r.PostFormValue("old"), r.PostFormValue("new"))
		if errors.Is(err, services.ErrAuthFailed) {
			http.Redirect(w, r, "/ui/account?err=wrong", http.StatusSeeOther)
			return
		}
		var ve *services.ValidationError
		if errors.As(err, &ve) {
			http.Redirect(w, r, "/ui/account?err=invalid", http.StatusSeeOther)
			return
		}
		if err != nil {
			log.Printf("ui change password: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "password changed")
		http.Redirect(w, r, "/ui/account?ok=password", http.StatusSeeOther)
	}))
	mux.HandleFunc("POST /ui/account/email", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		_, err := d.Service.ChangeEmail(r.Context(), u.ID, u.Email, r.PostFormValue("password"), r.PostFormValue("email"))
		if errors.Is(err, services.ErrAuthFailed) {
			http.Redirect(w, r, "/ui/account?err=wrong", http.StatusSeeOther)
			return
		}
		if errors.Is(err, services.ErrEmailTaken) {
			http.Redirect(w, r, "/ui/account?err=taken", http.StatusSeeOther)
			return
		}
		var ve *services.ValidationError
		if errors.As(err, &ve) {
			http.Redirect(w, r, "/ui/account?err=invalid", http.StatusSeeOther)
			return
		}
		if err != nil {
			log.Printf("ui change email: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "email changed")
		http.Redirect(w, r, "/ui/account?ok=email", http.StatusSeeOther)
	}))
	mux.HandleFunc("POST /ui/users/password", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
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
		err = d.Service.AdminSetPassword(r.Context(), id, r.PostFormValue("password"))
		var ve *services.ValidationError
		switch {
		case errors.Is(err, services.ErrNotFound):
			http.Redirect(w, r, "/ui/users?pw=missing", http.StatusSeeOther)
			return
		case errors.As(err, &ve):
			http.Redirect(w, r, "/ui/users?pw=invalid", http.StatusSeeOther)
			return
		case err != nil:
			log.Printf("ui admin set password: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "password reset")
		http.Redirect(w, r, "/ui/users?pw=ok", http.StatusSeeOther)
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

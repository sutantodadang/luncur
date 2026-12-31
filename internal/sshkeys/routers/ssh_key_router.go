// Package routers registers SSH key API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/sutantodadang/luncur/internal/sshkeys/services"
	"github.com/sutantodadang/luncur/internal/store"
)

// Dependencies supplies server auth, session, template and flash adapters.
type Dependencies struct {
	Service    services.SSHKeyService
	Authed     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	RenderPage func(http.ResponseWriter, *http.Request, string, any)
	CSRF       func(http.ResponseWriter, *http.Request) string
	Flash      func(http.ResponseWriter, string, string)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("POST /v1/ssh-keys", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		var req struct {
			Name      string `json:"name"`
			PublicKey string `json:"public_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if req.Name == "" {
			req.Name = "key"
		}
		if d.Service == nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		k, err := d.Service.Add(r.Context(), u.ID, req.Name, req.PublicKey)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"id": k.ID, "name": k.Name, "fingerprint": k.Fingerprint,
		})
	}))
	mux.HandleFunc("GET /v1/ssh-keys", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if d.Service == nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		list, err := d.Service.List(r.Context(), u.ID)
		if err != nil {
			log.Printf("list ssh keys: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		out := make([]map[string]any, 0, len(list))
		for _, k := range list {
			out = append(out, map[string]any{
				"id": k.ID, "name": k.Name, "fingerprint": k.Fingerprint, "created_at": k.CreatedAt,
			})
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("DELETE /v1/ssh-keys/{id}", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid key id")
			return
		}
		if d.Service == nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		if err := d.Service.Delete(r.Context(), u.ID, id); errors.Is(err, services.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no such key")
			return
		} else if err != nil {
			log.Printf("delete ssh key: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /ui/sshkeys", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if d.Service == nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		list, err := d.Service.List(r.Context(), u.ID)
		if err != nil {
			log.Printf("ui ssh keys: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.RenderPage(w, r, "sshkeys.html", map[string]any{
			"User": u, "Keys": list, "CSRF": d.CSRF(w, r), "IsAdmin": u.Role == "admin",
		})
	}))
	mux.HandleFunc("POST /ui/sshkeys", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		name := r.PostFormValue("name")
		if name == "" {
			name = "key"
		}
		if d.Service == nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if _, err := d.Service.Add(r.Context(), u.ID, name, r.PostFormValue("public_key")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		d.Flash(w, "ok", "ssh key added")
		http.Redirect(w, r, "/ui/sshkeys", http.StatusSeeOther)
	}))
	mux.HandleFunc("POST /ui/sshkeys/delete", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "invalid key id", http.StatusBadRequest)
			return
		}
		if d.Service == nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if err := d.Service.Delete(r.Context(), u.ID, id); err != nil && !errors.Is(err, services.ErrNotFound) {
			log.Printf("ui delete ssh key: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "ssh key removed")
		http.Redirect(w, r, "/ui/sshkeys", http.StatusSeeOther)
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

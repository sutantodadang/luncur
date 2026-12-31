// Package routers registers environment setup copy API and UI routes.
package routers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/envcopy/repositories"
	"github.com/sutantodadang/luncur/internal/envcopy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service             services.Service
	Authed              func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage              func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveProjectWrite func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	Flash               func(http.ResponseWriter, string, string)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("POST /v1/projects/{project}/envs/copy", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		HandleAPI(d, w, r, u)
	}))
	mux.HandleFunc("POST /ui/projects/{project}/envs/copy", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		HandleUI(d, w, r, u)
	}))
}

func HandleAPI(d Dependencies, w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := d.ResolveProjectWrite(w, r, u)
	if !ok {
		return
	}
	var req struct {
		Source string `json:"source"`
		Target string `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if req.Source == req.Target {
		writeError(w, http.StatusBadRequest, "bad_request", "source and target must differ")
		return
	}
	sum, err := d.Service.CopyByName(r.Context(), p.ID, req.Source, req.Target)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrSourceEnvNotFound):
			writeError(w, http.StatusNotFound, "not_found", "no such source environment")
		case errors.Is(err, services.ErrTargetEnvNotFound):
			writeError(w, http.StatusNotFound, "not_found", "no such target environment")
		default:
			log.Printf("copy env setup %s -> %s: %v", req.Source, req.Target, err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
		}
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func HandleUI(d Dependencies, w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := d.ResolveProjectWrite(w, r, u)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	from, to := r.PostFormValue("from"), r.PostFormValue("to")
	if from == to {
		http.Error(w, "source and target must differ", http.StatusBadRequest)
		return
	}
	sum, err := d.Service.CopyByName(r.Context(), p.ID, from, to)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrSourceEnvNotFound):
			http.Error(w, "no such source environment", http.StatusNotFound)
		case errors.Is(err, services.ErrTargetEnvNotFound):
			http.Error(w, "no such target environment", http.StatusNotFound)
		default:
			log.Printf("ui env copy %s -> %s: %v", from, to, err)
			http.Error(w, "internal error", http.StatusInternalServerError)
		}
		return
	}
	msg := fmt.Sprintf("copied %s to %s: %d apps created, %d updated, %d addons cloned",
		from, to, sum.AppsCreated, sum.AppsUpdated, sum.AddonsCloned)
	if len(sum.Warnings) > 0 {
		log.Printf("ui env copy warnings: %v", sum.Warnings)
		msg = fmt.Sprintf("%s (%d warnings, see server log)", msg, len(sum.Warnings))
	}
	d.Flash(w, "ok", msg)
	http.Redirect(w, r, "/ui/projects/"+p.Name, http.StatusSeeOther)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

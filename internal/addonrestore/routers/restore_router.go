// Package routers registers addon restore API routes.
package routers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/addonrestore/repositories"
	"github.com/sutantodadang/luncur/internal/addonrestore/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service             services.Service
	Authed              func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveProjectWrite func(http.ResponseWriter, *http.Request, store.User) (repositories.Project, bool)
	CheckKube           func(http.ResponseWriter) bool
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("POST /v1/projects/{project}/addons/{name}/restore", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		if !d.CheckKube(w) {
			return
		}
		a, err := d.Service.Prepare(r.Context(), p.ID, r.PathValue("name"))
		if err != nil {
			switch {
			case errors.Is(err, services.ErrNotFound):
				writeError(w, http.StatusNotFound, "not_found", "no such addon")
			case errors.Is(err, services.ErrExecUnavailable):
				writeError(w, http.StatusServiceUnavailable, "exec_unavailable", "kubernetes exec is not available")
			case errors.Is(err, services.ErrUnsupported):
				writeError(w, http.StatusBadRequest, "unsupported", services.ErrUnsupported.Error())
			default:
				log.Printf("get addon: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 2<<30)
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid multipart body")
			return
		}
		file, _, err := r.FormFile("dump")
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "missing dump file")
			return
		}
		defer file.Close()
		dump, err := io.ReadAll(file)
		if err != nil {
			log.Printf("read dump upload: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		if len(dump) == 0 {
			writeError(w, http.StatusBadRequest, "bad_request", "empty dump")
			return
		}
		if err := d.Service.Restore(r.Context(), a, dump); err != nil {
			log.Printf("restore addon %s: %v", a.Name, err)
			writeError(w, http.StatusBadGateway, "restore_failed", "could not restore addon data")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"restored": a.Name, "type": a.Type})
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

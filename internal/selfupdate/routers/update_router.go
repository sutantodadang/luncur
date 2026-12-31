// Package routers registers the server self-update route.
package routers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/selfupdate/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service   services.UpdateService
	AdminOnly func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("POST /v1/system/update", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		var req struct {
			Version string `json:"version"`
			Image   string `json:"image"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		img, err := d.Service.UpdateServerImage(r.Context(), req.Version, req.Image)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrKubeUnavailable):
				writeError(w, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured")
			case errors.Is(err, services.ErrInvalidRequest):
				writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			default:
				log.Printf("system update: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"image": img})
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

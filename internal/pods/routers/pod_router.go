// Package routers registers the app pods API route.
package routers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/sutantodadang/luncur/internal/pods/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service    services.PodService
	Authed     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveApp func(http.ResponseWriter, *http.Request, store.User) (namespace, app string, ok bool)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	handler := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		namespace, app, ok := d.ResolveApp(w, r, u)
		if !ok {
			return
		}
		pods, err := d.Service.AppPods(r.Context(), namespace, app)
		if errors.Is(err, services.ErrKubeUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "kube_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"pods": pods})
	})
	mux.HandleFunc("GET /v1/projects/{project}/apps/{app}/pods", handler)
	mux.HandleFunc("GET /v1/projects/{project}/envs/{env}/apps/{app}/pods", handler)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

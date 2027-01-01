// Package routers registers app metrics and Prometheus exposition routes.
package routers

import (
	"context"
	"encoding/json"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/appmetrics/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service    services.MetricsService
	Authed     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveApp func(http.ResponseWriter, *http.Request, store.User) (namespace, appName string, appID int64, ok bool)
	Token      func(context.Context) (string, error)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("GET /metrics/prometheus", func(w http.ResponseWriter, r *http.Request) {
		token, err := d.Token(r.Context())
		if err != nil || token == "" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if d.Service == nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		text, err := d.Service.Scrape(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte(text))
	})
	handleAppMetrics := func(w http.ResponseWriter, r *http.Request, u store.User) {
		namespace, appName, appID, ok := d.ResolveApp(w, r, u)
		if !ok {
			return
		}
		if d.Service == nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		m, err := d.Service.AppMetrics(r.Context(), namespace, appName, appID)
		if err != nil {
			log.Printf("count deployments: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"available": m.Available, "cpu_millicores": m.CPUMillicores, "memory_mib": m.MemoryMiB,
			"pods": m.Pods, "ready_replicas": m.ReadyReplicas, "desired_replicas": m.DesiredReplicas,
			"deploy_count": m.DeployCount,
		})
	}
	mux.HandleFunc("GET /v1/projects/{project}/apps/{app}/metrics", d.Authed(handleAppMetrics))
	mux.HandleFunc("GET /v1/projects/{project}/envs/{env}/apps/{app}/metrics", d.Authed(handleAppMetrics))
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

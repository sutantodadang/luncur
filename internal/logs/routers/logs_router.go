// Package routers registers runtime app log routes.
package routers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/logs/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Resolved struct {
	Namespace string
	Selector  string
}

type Dependencies struct {
	Service   services.Service
	Authed    func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	Resolve   func(http.ResponseWriter, *http.Request, store.User) (Resolved, bool)
	CheckKube func(http.ResponseWriter) bool
	SSEStart  func(http.ResponseWriter) (http.Flusher, bool)
	SSEData   func(http.ResponseWriter, http.Flusher, string)
	SSEEnd    func(http.ResponseWriter, http.Flusher, string)
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	handler := d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		res, ok := d.Resolve(w, r, u)
		if !ok {
			return
		}
		if !d.CheckKube(w) {
			return
		}
		follow := r.URL.Query().Get("follow") == "1"
		tail, since, err := services.ParseBounds(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		pods, err := d.Service.Pods(r.Context(), res.Namespace, res.Selector)
		if err != nil {
			if errors.Is(err, services.ErrNoPods) {
				writeError(w, http.StatusNotFound, "no_pods", "app has no running pods")
				return
			}
			log.Printf("list app pods: %v", err)
			writeError(w, http.StatusBadGateway, "kube_error", "could not list pods")
			return
		}
		fl, ok := d.SSEStart(w)
		if !ok {
			return
		}
		err = d.Service.Stream(r.Context(), res.Namespace, pods, follow, tail, since, func(line string) {
			d.SSEData(w, fl, line)
		})
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return
		}
		d.SSEEnd(w, fl, "eof")
	})
	mux.HandleFunc("GET /v1/projects/{project}/apps/{app}/logs", handler)
	mux.HandleFunc("GET /v1/projects/{project}/envs/{env}/apps/{app}/logs", handler)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

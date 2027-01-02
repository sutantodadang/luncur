// Package routers registers scoped native history endpoints.
package routers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	historyservices "github.com/sutantodadang/luncur/internal/history/services"
	"github.com/sutantodadang/luncur/internal/native"
	"k8s.io/apimachinery/pkg/types"
)

type Dependencies struct {
	Service historyservices.HistoryService
	Access  authservices.AccessService
}

func RegisterRoutes(mux *http.ServeMux, deps Dependencies) {
	mux.HandleFunc("GET /v1/native/{namespace}/history", func(w http.ResponseWriter, r *http.Request) {
		ns := r.PathValue("namespace")
		if _, err := deps.Access.Authorize(r.Context(), r, authservices.Scope{
			Namespace: ns, Group: "luncur.dev", Resource: "history", Verb: "get",
		}); err != nil {
			if errors.Is(err, authservices.ErrUnauthenticated) {
				http.Error(w, "authentication required", http.StatusUnauthorized)
			} else if errors.Is(err, authservices.ErrForbidden) {
				http.Error(w, "forbidden", http.StatusForbidden)
			} else {
				http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		if deps.Service == nil {
			http.Error(w, "history disabled", http.StatusNotImplemented)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		page, err := deps.Service.List(r.Context(), historyservices.Query{
			Namespace: ns, Kind: r.URL.Query().Get("kind"), Cursor: r.URL.Query().Get("cursor"),
			Limit: limit, From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"),
		})
		if err != nil {
			switch {
			case errors.Is(err, historyservices.ErrDisabled):
				http.Error(w, "history disabled", http.StatusNotImplemented)
			case errors.Is(err, historyservices.ErrInvalid):
				http.Error(w, err.Error(), http.StatusBadRequest)
			default:
				w.Header().Set("Retry-After", "5")
				http.Error(w, "history unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(page)
	})
	mux.HandleFunc("GET /v1/native/{namespace}/artifacts/{release}/{artifact}", func(w http.ResponseWriter, r *http.Request) {
		ns := r.PathValue("namespace")
		if _, err := deps.Access.Authorize(r.Context(), r, authservices.Scope{
			Namespace: ns, Group: "luncur.dev", Resource: "releases", Verb: "get", Name: r.PathValue("release"),
		}); err != nil {
			if errors.Is(err, authservices.ErrUnauthenticated) {
				http.Error(w, "authentication required", http.StatusUnauthorized)
			} else if errors.Is(err, authservices.ErrForbidden) {
				http.Error(w, "forbidden", http.StatusForbidden)
			} else {
				http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		if deps.Service == nil {
			http.Error(w, "artifacts disabled", http.StatusNotImplemented)
			return
		}
		ref := native.ReleaseRef{Name: r.PathValue("release"), UID: types.UID(r.URL.Query().Get("uid"))}
		if err := deps.Service.Stream(r.Context(), ref, r.PathValue("artifact"), w); err != nil {
			switch {
			case errors.Is(err, historyservices.ErrDisabled):
				http.Error(w, "artifacts disabled", http.StatusNotImplemented)
			case errors.Is(err, historyservices.ErrInvalid):
				http.Error(w, err.Error(), http.StatusBadRequest)
			default:
				w.Header().Set("Retry-After", "5")
				http.Error(w, "artifact unavailable", http.StatusServiceUnavailable)
			}
		}
	})
}

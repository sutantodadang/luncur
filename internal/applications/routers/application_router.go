// Package routers registers native application HTTP routes.
package routers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	applicationservices "github.com/sutantodadang/luncur/internal/applications/services"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

type Dependencies struct {
	Service applicationservices.ApplicationService
	Access  authservices.AccessService
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, authservices.ErrUnauthenticated):
		http.Error(w, "authentication required", http.StatusUnauthorized)
	case errors.Is(err, authservices.ErrForbidden):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, authservices.ErrUnavailable):
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
	case apierrors.IsUnauthorized(err):
		http.Error(w, "authentication required", http.StatusUnauthorized)
	case apierrors.IsForbidden(err):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, applicationservices.ErrConflict), apierrors.IsConflict(err):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, applicationservices.ErrInvalid), apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
	case errors.Is(err, applicationservices.ErrOverload):
		http.Error(w, err.Error(), http.StatusTooManyRequests)
	case apierrors.IsNotFound(err):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

func authorizeResource(w http.ResponseWriter, r *http.Request, d Dependencies, ns, resource, verb, name string) bool {
	if d.Access == nil {
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
		return false
	}
	if _, err := d.Access.Authorize(r.Context(), r, authservices.Scope{
		Namespace: ns, Group: "luncur.dev", Resource: resource, Verb: verb, Name: name,
	}); err != nil {
		writeErr(w, err)
		return false
	}
	return true
}

func authorize(w http.ResponseWriter, r *http.Request, d Dependencies, ns, verb, name string) bool {
	return authorizeResource(w, r, d, ns, "applications", verb, name)
}

func RegisterRoutes(mux *http.ServeMux, deps Dependencies) {
	mux.HandleFunc("GET /v1/native/{namespace}/applications", func(w http.ResponseWriter, r *http.Request) {
		ns := r.PathValue("namespace")
		if !authorize(w, r, deps, ns, "list", "") {
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		page, err := deps.Service.List(r.Context(), authservices.Scope{Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "list"}, r.URL.Query().Get("cursor"), limit)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	})
	mux.HandleFunc("POST /v1/native/{namespace}/applications", func(w http.ResponseWriter, r *http.Request) {
		ns := r.PathValue("namespace")
		if !authorize(w, r, deps, ns, "create", "") {
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil {
			http.Error(w, "invalid JSON", http.StatusUnprocessableEntity)
			return
		}
		name := r.URL.Query().Get("name")
		if name == "" {
			if meta, ok := payload["metadata"].(map[string]any); ok {
				name, _ = meta["name"].(string)
			}
		}
		if name == "" {
			http.Error(w, "name required", http.StatusUnprocessableEntity)
			return
		}
		v, err := deps.Service.Change(r.Context(), applicationservices.Change{
			Scope:     authservices.Scope{Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "create", Name: name},
			Operation: "create", Payload: payload, IdempotencyKey: r.Header.Get("Idempotency-Key"),
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, v)
	})
	mux.HandleFunc("GET /v1/native/{namespace}/applications/{name}", func(w http.ResponseWriter, r *http.Request) {
		ns, name := r.PathValue("namespace"), r.PathValue("name")
		if !authorize(w, r, deps, ns, "get", name) {
			return
		}
		v, err := deps.Service.Get(r.Context(), authservices.Scope{Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "get", Name: name})
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	RegisterChangeRoutes(mux, deps)
}

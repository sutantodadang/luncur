package routers

import (
	"encoding/json"
	"net/http"

	applicationservices "github.com/sutantodadang/luncur/internal/applications/services"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
)

func RegisterChangeRoutes(mux *http.ServeMux, deps Dependencies) {
	mux.HandleFunc("DELETE /v1/native/{namespace}/applications/{name}", func(w http.ResponseWriter, r *http.Request) {
		ns, name := r.PathValue("namespace"), r.PathValue("name")
		if !authorize(w, r, deps, ns, "delete", name) {
			return
		}
		v, err := deps.Service.Change(r.Context(), applicationservices.Change{
			Scope:           authservices.Scope{Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "delete", Name: name},
			UID:             r.Header.Get("X-Luncur-UID"),
			ResourceVersion: r.Header.Get("X-Luncur-ResourceVersion"),
			Operation:       "delete",
			IdempotencyKey:  r.Header.Get("Idempotency-Key"),
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	for _, operation := range []string{"deploy", "scale", "references", "build", "promote", "rollback"} {
		op := operation
		mux.HandleFunc("POST /v1/native/{namespace}/applications/{name}/"+op, func(w http.ResponseWriter, r *http.Request) {
			ns, name := r.PathValue("namespace"), r.PathValue("name")
			scopeVerb := "patch"
			if op == "build" {
				scopeVerb = "get"
				if !authorizeResource(w, r, deps, ns, "applications", "get", name) {
					return
				}
				if !authorizeResource(w, r, deps, ns, "builds", "create", "") {
					return
				}
			} else if !authorize(w, r, deps, ns, "patch", name) {
				return
			}
			var payload map[string]any
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil {
				http.Error(w, "invalid JSON", http.StatusUnprocessableEntity)
				return
			}
			v, err := deps.Service.Change(r.Context(), applicationservices.Change{
				Scope:           authservices.Scope{Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: scopeVerb, Name: name},
				UID:             r.Header.Get("X-Luncur-UID"),
				ResourceVersion: r.Header.Get("X-Luncur-ResourceVersion"),
				Operation:       op,
				Payload:         payload,
				IdempotencyKey:  r.Header.Get("Idempotency-Key"),
			})
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, http.StatusAccepted, v)
		})
	}
}

package routers

import (
	"encoding/json"
	"errors"
	"net/http"

	authservices "github.com/sutantodadang/luncur/internal/auth/services"
)

type NativeAccessDependencies struct {
	Access authservices.AccessService
}

func RegisterNativeAccessRoutes(mux *http.ServeMux, deps NativeAccessDependencies) {
	mux.HandleFunc("GET /v1/native/{namespace}/access", func(w http.ResponseWriter, r *http.Request) {
		if deps.Access == nil {
			http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
			return
		}
		ns := r.PathValue("namespace")
		writeAuthErr := func(err error) {
			switch {
			case errors.Is(err, authservices.ErrUnauthenticated):
				http.Error(w, "authentication required", http.StatusUnauthorized)
			case errors.Is(err, authservices.ErrForbidden):
				http.Error(w, "forbidden", http.StatusForbidden)
			default:
				http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
			}
		}
		if _, err := deps.Access.Authorize(r.Context(), r, authservices.Scope{
			Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "get",
		}); err != nil {
			writeAuthErr(err)
			return
		}
		capabilities := map[string]bool{"get": true, "list": false}
		if _, err := deps.Access.Authorize(r.Context(), r, authservices.Scope{
			Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "list",
		}); err == nil {
			capabilities["list"] = true
		} else if errors.Is(err, authservices.ErrUnauthenticated) || errors.Is(err, authservices.ErrUnavailable) {
			writeAuthErr(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"namespace": ns,
			"capabilities": map[string]any{
				"applications": capabilities,
			},
		})
	})
}

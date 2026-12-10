// Package routers registers HTTP routes for install settings.
package routers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/sutantodadang/luncur/internal/secret"
	"github.com/sutantodadang/luncur/internal/settings/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func RegisterSettingSecretRoute(mux *http.ServeMux, reader services.SettingSecretReader, canReveal func(string) bool, adminPage func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /ui/settings/{key}/reveal", adminPage(func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		if !canReveal(key) {
			http.NotFound(w, r)
			return
		}
		value, err := reader.ReadSecret(key)
		switch {
		case errors.Is(err, store.ErrNotFound):
			http.NotFound(w, r)
		case errors.Is(err, secret.ErrSealerUnavailable):
			http.Error(w, "sealer is not configured", http.StatusServiceUnavailable)
		case err != nil:
			http.Error(w, "internal error", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(map[string]string{"value": value})
		}
	}))
}

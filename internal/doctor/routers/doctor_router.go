// Package routers registers doctor API and UI routes.
package routers

import (
	"encoding/json"
	"net/http"

	"github.com/sutantodadang/luncur/internal/doctor/services"
	"github.com/sutantodadang/luncur/internal/store"
)

// Dependencies supplies server auth, session, render and CSRF adapters.
type Dependencies struct {
	Service    services.DoctorService
	Version    string
	AdminOnly  func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIAdmin    func(http.ResponseWriter, store.User) bool
	RenderPage func(http.ResponseWriter, *http.Request, string, any)
	CSRF       func(http.ResponseWriter, *http.Request) string
}

type uiDoctorRow struct {
	Name, Status, Detail, Chip string
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("GET /v1/doctor", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		var checks []services.Check
		if d.Service != nil {
			checks = d.Service.Run(r.Context())
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"server_version": d.Version,
			"checks":         checks,
		})
	}))
	mux.HandleFunc("GET /ui/doctor", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		var checks []services.Check
		if d.Service != nil {
			checks = d.Service.Run(r.Context())
		}
		rows := make([]uiDoctorRow, 0, len(checks))
		for _, c := range checks {
			chip := "chip-muted"
			switch c.Status {
			case "ok":
				chip = "chip-ok"
			case "warn":
				chip = "chip-warn"
			case "fail":
				chip = "chip-bad"
			}
			rows = append(rows, uiDoctorRow{Name: c.Name, Status: c.Status, Detail: c.Detail, Chip: chip})
		}
		d.RenderPage(w, r, "doctor.html", map[string]any{
			"User": u, "Version": d.Version, "Checks": rows,
			"CSRF": d.CSRF(w, r), "IsAdmin": true,
		})
	}))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

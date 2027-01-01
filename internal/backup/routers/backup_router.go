// Package routers registers backup API and UI routes.
package routers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path/filepath"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
	"github.com/sutantodadang/luncur/internal/backup/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service    services.BackupService
	AdminOnly  func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIAdmin    func(http.ResponseWriter, store.User) bool
	RenderPage func(http.ResponseWriter, *http.Request, string, any)
	CSRF       func(http.ResponseWriter, *http.Request) string
	Flash      func(http.ResponseWriter, string, string)
}

type uiBackupRow struct {
	ID        int64
	File      string
	Size      string
	Uploaded  bool
	CreatedAt string
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func backupJSON(b repositories.Backup, warnings []string) map[string]any {
	out := map[string]any{
		"id": b.ID, "path": b.Path, "size_bytes": b.SizeBytes,
		"uploaded": b.Uploaded, "created_at": b.CreatedAt,
	}
	if warnings != nil {
		out["warnings"] = warnings
	}
	return out
}

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("POST /v1/backups", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		var req struct {
			NoUpload bool `json:"no_upload"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
				writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
				return
			}
		}
		b, warnings, err := d.Service.Create(r.Context(), !req.NoUpload)
		if err != nil {
			log.Printf("create backup: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		if warnings == nil {
			warnings = []string{}
		}
		writeJSON(w, http.StatusCreated, backupJSON(b, warnings))
	}))
	mux.HandleFunc("GET /v1/backups", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		rows, err := d.Service.List(r.Context())
		if err != nil {
			log.Printf("list backups: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		out := make([]map[string]any, 0, len(rows))
		for _, b := range rows {
			out = append(out, backupJSON(b, nil))
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("POST /v1/backups/prune", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		removed, err := d.Service.Prune(r.Context())
		if err != nil {
			log.Printf("prune backups: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
	}))
	mux.HandleFunc("GET /ui/backups", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		rows, err := d.Service.List(r.Context())
		if err != nil {
			log.Printf("ui backups: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		out := make([]uiBackupRow, 0, len(rows))
		for _, b := range rows {
			out = append(out, uiBackupRow{ID: b.ID, File: filepath.Base(b.Path), Size: humanBytes(b.SizeBytes), Uploaded: b.Uploaded, CreatedAt: b.CreatedAt})
		}
		d.RenderPage(w, r, "backups.html", map[string]any{
			"User": u, "Backups": out, "CSRF": d.CSRF(w, r), "IsAdmin": true,
		})
	}))
	mux.HandleFunc("POST /ui/backups", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		if _, _, err := d.Service.Create(r.Context(), true); err != nil {
			log.Printf("ui create backup: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "backup created")
		http.Redirect(w, r, "/ui/backups", http.StatusSeeOther)
	}))
	mux.HandleFunc("POST /ui/backups/prune", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		if _, err := d.Service.Prune(r.Context()); err != nil {
			log.Printf("ui prune backups: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "old backups pruned")
		http.Redirect(w, r, "/ui/backups", http.StatusSeeOther)
	}))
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

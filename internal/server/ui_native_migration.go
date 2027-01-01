package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/sutantodadang/luncur/internal/nativemigration"
	"github.com/sutantodadang/luncur/internal/store"
)

// The legacy dashboard may inspect its own metadata, but deliberately cannot
// bootstrap cluster-scoped CRDs, stage applications or switch traffic here.
// Those actions still require the separately reviewed native migration plans.
func (s *server) handleUINativeMigration(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.uiAdmin(w, u) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	report, err := nativemigration.ReadLegacyInventoryDB(ctx, s.st.DB(), 1000, false)
	if err != nil {
		log.Printf("native migration inventory: %v", err)
		http.Error(w, "Cannot complete migration inventory. Retry or use the offline inventory command with a reviewed SQLite backup.", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Query().Get("format") == "json" {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="luncur-native-inventory.json"`)
		_ = json.NewEncoder(w).Encode(report)
		return
	}
	s.renderPage(w, r, "native_migration.html", map[string]any{
		"User": u, "IsAdmin": true, "Version": s.version, "Report": report, "CSRF": s.csrf(w, r),
	})
}

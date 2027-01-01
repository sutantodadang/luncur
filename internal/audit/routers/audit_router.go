package routers

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/sutantodadang/luncur/internal/audit/repositories"
	"github.com/sutantodadang/luncur/internal/audit/services"
	"github.com/sutantodadang/luncur/internal/store"
)

// Dependencies lets the server supply its existing auth, admin, template and
// CSRF adapters while the audit router owns route behavior.
type Dependencies struct {
	Service    services.AuditService
	AdminOnly  func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage     func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIAdmin    func(http.ResponseWriter, store.User) bool
	RenderPage func(http.ResponseWriter, *http.Request, string, any)
	CSRF       func(http.ResponseWriter, *http.Request) string
}

type entryJSON struct {
	ID        int64  `json:"id"`
	CreatedAt string `json:"created_at"`
	UserEmail string `json:"user_email"`
	Action    string `json:"action"`
	Target    string `json:"target"`
}

const pageSize = 50

// RegisterRoutes registers the admin API and UI audit routes.
func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("GET /v1/audit", d.AdminOnly(func(w http.ResponseWriter, r *http.Request, _ store.User) {
		if d.Service == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": map[string]string{"code": "internal", "message": "internal error"},
			})
			return
		}
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		entries, err := d.Service.List(r.Context(), repositories.Query{
			Limit: limit, Offset: offset, User: q.Get("user"), Contains: q.Get("contains"),
		})
		if err != nil {
			log.Printf("list audit: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": map[string]string{"code": "internal", "message": "internal error"},
			})
			return
		}
		out := make([]entryJSON, 0, len(entries))
		for _, e := range entries {
			out = append(out, entryJSON{ID: e.ID, CreatedAt: e.CreatedAt, UserEmail: e.UserEmail, Action: e.Action, Target: e.Target})
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": out})
	}))
	mux.HandleFunc("GET /ui/audit", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !d.UIAdmin(w, u) {
			return
		}
		if d.Service == nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		q := r.URL.Query()
		user := strings.TrimSpace(q.Get("user"))
		contains := strings.TrimSpace(q.Get("contains"))
		page, _ := strconv.Atoi(q.Get("page"))
		if page < 0 {
			page = 0
		}
		entries, err := d.Service.List(r.Context(), repositories.Query{
			Limit: pageSize + 1, Offset: page * pageSize, User: user, Contains: contains,
		})
		if err != nil {
			log.Printf("ui audit: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		hasNext := len(entries) > pageSize
		if hasNext {
			entries = entries[:pageSize]
		}
		d.RenderPage(w, r, "audit.html", map[string]any{
			"User": u, "Entries": entries,
			"CSRF": d.CSRF(w, r), "IsAdmin": u.Role == "admin",
			"FilterUser": user, "FilterContains": contains,
			"Page": page, "PageDisplay": page + 1, "PrevPage": page - 1, "NextPage": page + 1,
			"HasPrev": page > 0, "HasNext": hasNext,
			"Filtered": user != "" || contains != "",
		})
	}))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

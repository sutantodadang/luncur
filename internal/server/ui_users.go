package server

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/sutantodadang/luncur/internal/store"
)

// uiInviteRow is users.html's per-invite view model.
type uiInviteRow struct {
	Token     string
	Role      string
	ExpiresAt string
	Used      bool
}

func (s *server) handleUIUsers(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.uiAdmin(w, u) {
		return
	}
	users, err := s.st.ListUsers()
	if err != nil {
		log.Printf("ui users: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	invites, err := s.invites.List(r.Context())
	if err != nil {
		log.Printf("ui invites: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	rows := make([]uiInviteRow, 0, len(invites))
	for _, i := range invites {
		rows = append(rows, uiInviteRow{Token: i.Token, Role: i.Role, ExpiresAt: i.ExpiresAt, Used: i.UsedBy != 0})
	}
	var mailNote string
	switch r.URL.Query().Get("mail") {
	case "sent":
		mailNote = "invite emailed"
	case "failed":
		mailNote = "invite created, but the email failed - copy the link below"
	}
	var pwNote string
	switch r.URL.Query().Get("pw") {
	case "ok":
		pwNote = "password updated"
	case "invalid":
		pwNote = "password must be at least 8 characters"
	case "missing":
		pwNote = "no such user"
	}
	s.renderPage(w, r, "users.html", map[string]any{
		"User": u, "Users": users, "Invites": rows, "Self": u.ID,
		"CSRF": s.csrf(w, r), "IsAdmin": u.Role == "admin",
		"MailNote": mailNote, "PwNote": pwNote,
	})
}

func (s *server) handleUIUserDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.uiAdmin(w, u) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return
	}
	if id == u.ID {
		http.Error(w, "cannot delete yourself", http.StatusBadRequest)
		return
	}
	if err := s.st.DeleteUser(id); err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("ui delete user: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	flash(w, "ok", "user deleted")
	http.Redirect(w, r, "/ui/users", http.StatusSeeOther)
}

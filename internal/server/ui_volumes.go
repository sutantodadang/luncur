package server

import (
	"log"
	"net/http"
	"strconv"

	"github.com/sutantodadang/luncur/internal/store"
)

// handleUIVolumeAdd is handleAddVolume's UI twin: same shared addVolume
// core, redirect instead of JSON.
func (s *server) handleUIVolumeAdd(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.uiProjectWrite(w, r, u)
	if !ok {
		return
	}
	a, ok := s.uiApp(w, r, p)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	size, err := strconv.Atoi(r.PostFormValue("size_gb"))
	if err != nil {
		http.Error(w, "invalid size", http.StatusBadRequest)
		return
	}

	env, ok := s.uiAppEnv(w, a)
	if !ok {
		return
	}
	if _, err := s.addVolume(r.Context(), p, env, a, r.PostFormValue("name"), r.PostFormValue("path"), size); err != nil {
		status, _, msg := classifyVolumeError(err)
		if status == http.StatusInternalServerError {
			log.Printf("ui add volume: %v", err)
		}
		http.Error(w, msg, status)
		return
	}
	flash(w, "ok", "volume added")
	uiRedirect(w, r, p, a, tabData)
}

// handleUIVolumeUpdate is handleUpdateVolume's UI twin: same shared
// updateVolume core, redirect instead of JSON.
func (s *server) handleUIVolumeUpdate(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.uiProjectWrite(w, r, u)
	if !ok {
		return
	}
	a, ok := s.uiApp(w, r, p)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	size, err := strconv.Atoi(r.PostFormValue("size_gb"))
	if err != nil {
		http.Error(w, "invalid size", http.StatusBadRequest)
		return
	}
	path := r.PostFormValue("path")
	env, ok := s.uiAppEnv(w, a)
	if !ok {
		return
	}
	name := r.PostFormValue("name")
	if _, err := s.updateVolume(r.Context(), p, env, a, name, &path, &size); err != nil {
		status, _, msg := classifyVolumeError(err)
		if status == http.StatusInternalServerError {
			log.Printf("ui update volume: %v", err)
		}
		http.Error(w, msg, status)
		return
	}
	flash(w, "ok", "volume updated")
	uiRedirect(w, r, p, a, tabData)
}

// handleUIVolumeRemove is handleDeleteVolume's UI twin: same shared
// removeVolume core (purge via checkbox), redirect instead of JSON.
func (s *server) handleUIVolumeRemove(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.uiProjectWrite(w, r, u)
	if !ok {
		return
	}
	a, ok := s.uiApp(w, r, p)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}

	purge := r.PostFormValue("purge") != ""
	env, ok := s.uiAppEnv(w, a)
	if !ok {
		return
	}
	if err := s.removeVolume(r.Context(), p, env, a, r.PostFormValue("name"), purge); err != nil {
		status, _, msg := classifyVolumeError(err)
		if status == http.StatusInternalServerError {
			log.Printf("ui remove volume: %v", err)
		}
		http.Error(w, msg, status)
		return
	}
	flash(w, "ok", "volume removed")
	uiRedirect(w, r, p, a, tabData)
}

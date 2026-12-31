package server

import (
	"io"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/store"
)

// handleRestoreAddon restores a postgres/redis addon's logical dump,
// uploaded as multipart field "dump" — the exact inverse of the backup
// archive's addons/* member. minio/mlflow addons have no logical dump and
// are rejected with 400.
func (s *server) handleRestoreAddon(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.requireProjectWrite(w, u, r.PathValue("project"))
	if !ok {
		return
	}
	if !s.requireKube(w) {
		return
	}
	a, ok := s.requireAddon(w, p, r.PathValue("name"))
	if !ok {
		return
	}
	if s.execer == nil {
		writeError(w, http.StatusServiceUnavailable, "exec_unavailable", "kubernetes exec is not available")
		return
	}
	if a.Type != "postgres" && a.Type != "redis" {
		writeError(w, http.StatusBadRequest, "unsupported", errRestoreUnsupported.Error())
		return
	}

	// 2 GiB: generous ceiling for a logical dump; backup already holds a
	// whole addon dump in memory the same way.
	r.Body = http.MaxBytesReader(w, r.Body, 2<<30)
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid multipart body")
		return
	}
	file, _, err := r.FormFile("dump")
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "missing dump file")
		return
	}
	defer file.Close()
	dump, err := io.ReadAll(file)
	if err != nil {
		log.Printf("read dump upload: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	if len(dump) == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "empty dump")
		return
	}

	if err := s.restoreAddon(r.Context(), a, dump); err != nil {
		log.Printf("restore addon %s: %v", a.Name, err)
		writeError(w, http.StatusBadGateway, "restore_failed", "could not restore addon data")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"restored": a.Name, "type": a.Type})
}

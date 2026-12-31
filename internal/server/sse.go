package server

import (
	"net/http"

	sseservices "github.com/sutantodadang/luncur/internal/sse/services"
)

// sseStart switches the response into event-stream mode. Returns false
// (having written a 500) when the writer can't flush.
func sseStart(w http.ResponseWriter) (http.Flusher, bool) {
	fl, ok := sseservices.Start(w)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
	}
	return fl, ok
}

func sseData(w http.ResponseWriter, fl http.Flusher, line string) {
	sseservices.Data(w, fl, line)
}

func sseEnd(w http.ResponseWriter, fl http.Flusher, msg string) {
	sseservices.End(w, fl, msg)
}

// followFile tails path from offset, emitting complete lines as SSE data
// events. done() is polled between reads; when it reports true AND the
// file is drained, the final status is sent as the end event.
func (s *server) followFile(w http.ResponseWriter, fl http.Flusher, r *http.Request, path string, done func() (bool, string)) {
	sseservices.Follower{}.Follow(w, fl, r.Context(), path, done)
}

// Package services contains Server-Sent Events framing and file-tailing helpers.
package services

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// DefaultFollowInterval is the default poll delay between followFile reads.
const DefaultFollowInterval = 500 * time.Millisecond

// Start switches the response into event-stream mode. Returns false when the
// writer can't flush; the caller is responsible for writing an error response.
func Start(w http.ResponseWriter) (http.Flusher, bool) {
	fl, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	return fl, true
}

// Data writes one SSE data event and flushes it.
func Data(w io.Writer, fl http.Flusher, line string) {
	fmt.Fprintf(w, "data: %s\n\n", strings.TrimRight(line, "\r\n"))
	fl.Flush()
}

// End writes the terminal SSE end event and flushes it.
func End(w io.Writer, fl http.Flusher, msg string) {
	fmt.Fprintf(w, "event: end\ndata: %s\n\n", msg)
	fl.Flush()
}

// Follower tails a log file and emits complete lines as SSE data events.
// Zero values pick the defaults (DefaultFollowInterval, time.After).
type Follower struct {
	Interval time.Duration
	After    func(time.Duration) <-chan time.Time
}

// Follow tails path, emitting complete lines as SSE data events. done is
// polled between reads; when it reports true AND the file is drained, the
// final status is sent as the end event.
func (f Follower) Follow(w io.Writer, fl http.Flusher, ctx context.Context, path string, done func() (bool, string)) {
	interval := f.Interval
	if interval <= 0 {
		interval = DefaultFollowInterval
	}
	after := f.After
	if after == nil {
		after = time.After
	}
	var off int64
	var partial string
	for {
		fh, err := os.Open(path)
		if err == nil {
			if _, err = fh.Seek(off, io.SeekStart); err == nil {
				b, _ := io.ReadAll(fh)
				off += int64(len(b))
				partial += string(b)
				for {
					line, rest, found := strings.Cut(partial, "\n")
					if !found {
						break
					}
					Data(w, fl, line)
					partial = rest
				}
			}
			fh.Close()
		}
		finished, status := done()
		if finished {
			if partial != "" {
				Data(w, fl, partial)
			}
			End(w, fl, status)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-after(interval):
		}
	}
}

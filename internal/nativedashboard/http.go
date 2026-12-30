package nativedashboard

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	staticassets "github.com/sutantodadang/luncur/internal/server/static"
)

//go:embed web/*
var web embed.FS

// Handler serves an embedded, read-only dashboard and SSE over a loopback
// listener. Reject non-loopback Hosts to prevent DNS-rebinding access.
func (d *Dashboard) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		serveAsset(w, "web/index.html", "text/html; charset=utf-8")
	})
	mux.HandleFunc("GET /assets/style.css", func(w http.ResponseWriter, _ *http.Request) {
		serveAsset(w, "web/style.css", "text/css; charset=utf-8")
	})
	mux.HandleFunc("GET /assets/dashboard.js", func(w http.ResponseWriter, _ *http.Request) {
		serveAsset(w, "web/dashboard.js", "text/javascript; charset=utf-8")
	})
	mux.HandleFunc("GET /assets/{font}", font)
	mux.HandleFunc("GET /events", d.events)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !d.hub.ready() {
			http.Error(w, "Kubernetes watches not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; connect-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if !loopbackHost(r.Host) || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host) ||
			r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Sec-Fetch-Site") == "same-site" {
			http.Error(w, "dashboard requires a same-origin loopback request", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func loopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]"
}
func serveAsset(w http.ResponseWriter, name, contentType string) {
	data, err := web.ReadFile(name)
	if err != nil {
		http.Error(w, "asset unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
}
func font(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("font")
	switch name {
	case "plex-sans-400.woff2", "plex-sans-500.woff2", "plex-sans-600.woff2", "plex-sans-700.woff2", "plex-mono-400.woff2", "plex-mono-500.woff2", "plex-mono-600.woff2":
	default:
		http.NotFound(w, r)
		return
	}
	data, err := staticassets.Fonts.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "font/woff2")
	_, _ = w.Write(data)
}

// Every reconnect starts with an atomic snapshot; no Last-Event-ID history or
// cross-replica broker is required. Bound writes even if a client stops reading.
func (d *Dashboard) events(w http.ResponseWriter, r *http.Request) {
	d.stream(w, r, 15*time.Second, 10*time.Second)
}

func (d *Dashboard) stream(w http.ResponseWriter, r *http.Request, heartbeat, writeTimeout time.Duration) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		http.Error(w, "streaming unavailable", http.StatusInternalServerError)
		return
	}
	initial, sub, ok := d.hub.subscribe()
	if !ok {
		w.Header().Set("Retry-After", "3")
		http.Error(w, "dashboard stream limit reached", http.StatusServiceUnavailable)
		return
	}
	defer d.hub.unsubscribe(sub)
	snap, err := encodeSnapshot(initial)
	if err != nil {
		http.Error(w, "snapshot unavailable", http.StatusInternalServerError)
		return
	}
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	write := func(data string) error {
		deadlineErr := controller.SetWriteDeadline(time.Now().Add(writeTimeout))
		if deadlineErr != nil && !errors.Is(deadlineErr, http.ErrNotSupported) {
			return deadlineErr
		}
		if _, err := io.WriteString(w, data); err != nil {
			return err
		}
		if err := controller.Flush(); err != nil {
			return err
		}
		// Clear the deadline during the idle interval. Once a net/http write
		// deadline has expired it cannot reliably be extended by the next beat.
		if deadlineErr == nil {
			return controller.SetWriteDeadline(time.Time{})
		}
		return nil
	}
	send := func(e event) error { return write("event: " + e.name + "\ndata: " + string(e.data) + "\n\n") }
	if err = write("retry: 2000\n\n"); err != nil {
		return
	}
	if err = send(snap); err != nil {
		return
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		// Prefer eviction/cancellation to draining the bounded backlog.
		select {
		case <-sub.done:
			return
		case <-r.Context().Done():
			return
		default:
		}
		select {
		case <-sub.done:
			return
		case <-r.Context().Done():
			return
		case e := <-sub.events:
			if err = send(e); err != nil {
				return
			}
		case <-ticker.C:
			if err = write("event: heartbeat\ndata: {}\n\n"); err != nil {
				return
			}
		}
	}
}

// ListenAddress validates the local TCP port and returns a loopback address.
// No bind-all option is intentionally provided until per-user auth exists.
func ListenAddress(port int) (string, error) {
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("dashboard port must be between 1 and 65535")
	}
	return fmt.Sprintf("127.0.0.1:%d", port), nil
}

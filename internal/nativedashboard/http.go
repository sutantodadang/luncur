package nativedashboard

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"time"

	staticassets "github.com/sutantodadang/luncur/internal/server/static"
	"k8s.io/client-go/rest"
)

//go:embed web/*
var web embed.FS

// Handler serves an embedded, read-only dashboard and SSE over a loopback
// listener. Reject non-loopback Hosts to prevent DNS-rebinding access.
func (d *Dashboard) Handler() http.Handler {
	return d.handler(nil, nil, nil)
}

// TeamHandler authenticates requests via the Kubernetes API, authorizes the
// entire shared watch scope and renews authorization on long-lived streams.
// Use only on a TLS listener and preserve the public Host through the gateway.
func (d *Dashboard) TeamHandler(publicURL string, cfg *rest.Config) (http.Handler, error) {
	return d.teamHandler(publicURL, cfg, false)
}

// TeamMutationHandler explicitly enables the narrow Application mutation API.
// It uses the caller's Kubernetes bearer token, never the watch reader.
func (d *Dashboard) TeamMutationHandler(publicURL string, cfg *rest.Config) (http.Handler, error) {
	return d.teamHandler(publicURL, cfg, true)
}

func (d *Dashboard) teamHandler(publicURL string, cfg *rest.Config, enableMutations bool) (http.Handler, error) {
	origin, err := TeamOrigin(publicURL)
	if err != nil {
		return nil, err
	}
	access, err := newTeamAccess(cfg, d.scope)
	if err != nil {
		return nil, err
	}
	var mutationAPI *mutations
	if enableMutations {
		mutationAPI, err = newMutations(access, origin.String())
		if err != nil {
			return nil, err
		}
	}
	return d.handler(origin, access, mutationAPI), nil
}

func (d *Dashboard) handler(origin *url.URL, access *teamAccess, mutationAPI *mutations) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if access == nil {
			serveAsset(w, "web/index.html", "text/html; charset=utf-8")
			return
		}
		if status := access.authorize(r.Context(), bearer(r)); status != http.StatusOK {
			denyAccess(w, status)
			return
		}
		data, err := web.ReadFile("web/index.html")
		if err != nil {
			http.Error(w, "asset unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		attrs := `data-theme="dark" data-team-mode="true"`
		if mutationAPI != nil {
			attrs += ` data-mutations="true"`
		}
		_, _ = w.Write(bytes.Replace(data, []byte(`data-theme="dark"`), []byte(attrs), 1))
	})
	mux.HandleFunc("GET /assets/style.css", func(w http.ResponseWriter, _ *http.Request) {
		serveAsset(w, "web/style.css", "text/css; charset=utf-8")
	})
	mux.HandleFunc("GET /assets/mutations.js", func(w http.ResponseWriter, _ *http.Request) {
		serveAsset(w, "web/mutations.js", "text/javascript; charset=utf-8")
	})
	if mutationAPI != nil {
		mux.HandleFunc("GET /api/applications/{name}/mutation", mutationAPI.serve)
		mux.HandleFunc("POST /api/applications/{name}/mutation", mutationAPI.serve)
	}
	mux.HandleFunc("GET /assets/dashboard.js", func(w http.ResponseWriter, _ *http.Request) {
		serveAsset(w, "web/dashboard.js", "text/javascript; charset=utf-8")
	})
	mux.HandleFunc("GET /assets/{font}", font)
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		if access == nil {
			d.events(w, r)
			return
		}
		token := bearer(r)
		check := func(ctx context.Context) int { return access.authorize(ctx, token) }
		if status := check(r.Context()); status != http.StatusOK {
			denyAccess(w, status)
			return
		}
		d.streamAuthorized(w, r, 15*time.Second, 10*time.Second, accessLease, check)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !d.hub.ready() {
			http.Error(w, "Kubernetes watches not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	base := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; connect-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		expectedOrigin := "http://" + r.Host
		validHost := loopbackHost(r.Host)
		if origin != nil {
			expectedOrigin = origin.String()
			validHost = r.TLS != nil && r.Host == origin.Host
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		crossSite := r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Sec-Fetch-Site") == "same-site"
		// An OIDC gateway may redirect a top-level document navigation from
		// the IdP. Permit only the read-only shell, never a cross-site SSE.
		teamNavigation := origin != nil && r.Method == http.MethodGet && r.URL.Path == "/" &&
			r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document"
		if !validHost || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != expectedOrigin) || (crossSite && !teamNavigation) {
			http.Error(w, "dashboard requires a same-origin request on its configured listener", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
	if d.m != nil {
		return d.m.wrapHTTP(base)
	}
	return base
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
	d.streamAuthorized(w, r, heartbeat, writeTimeout, 0, nil)
}

// Spread periodic reviews across the final sixth of the configured interval
// without ever extending a successful authorization beyond the lease.
func renewalDelay(lease time.Duration) time.Duration {
	window := lease / 6
	if window <= 0 {
		return lease
	}
	return lease - time.Duration(rand.Int64N(int64(window)+1))
}

func (d *Dashboard) streamAuthorized(w http.ResponseWriter, r *http.Request, heartbeat, writeTimeout, lease time.Duration, check func(context.Context) int) {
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
	streamStart := time.Now()
	if d.m != nil {
		d.m.sseConnections.Inc()
		if r.URL.Query().Get("reconnect") == "1" {
			d.m.sseReconnects.Inc()
		}
		defer func() { d.m.sseDuration.Observe(time.Since(streamStart).Seconds()) }()
	}
	snap, err := initial.encoded()
	if err != nil {
		http.Error(w, "snapshot unavailable", http.StatusInternalServerError)
		return
	}
	// A slow consumer may have been evicted while a large initial snapshot
	// was being assembled. Do not transmit a frame it can no longer follow.
	select {
	case <-sub.done:
		w.Header().Set("Retry-After", "3")
		http.Error(w, "dashboard stream no longer current", http.StatusServiceUnavailable)
		return
	case <-r.Context().Done():
		return
	default:
	}
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	write := func(data []byte) error {
		deadlineErr := controller.SetWriteDeadline(time.Now().Add(writeTimeout))
		if deadlineErr != nil && !errors.Is(deadlineErr, http.ErrNotSupported) {
			return deadlineErr
		}
		if _, err := w.Write(data); err != nil {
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
	send := func(e event) error { return write(e.wire) }
	if err = write([]byte("retry: 2000\n\n")); err != nil {
		if d.m != nil {
			d.m.sseSendErrors.Inc()
		}
		return
	}
	if err = send(snap); err != nil {
		if d.m != nil {
			d.m.sseSendErrors.Inc()
		}
		return
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	var authTimer *time.Timer
	var authDue <-chan time.Time
	var expires time.Time
	if check != nil {
		delay := renewalDelay(lease)
		expires = time.Now().Add(delay)
		authTimer = time.NewTimer(delay)
		defer authTimer.Stop()
		authDue = authTimer.C
	}
	// Check before every outgoing delta as well as on the timer so a busy
	// stream cannot indefinitely postpone revocation. During reviews no
	// resource data is sent; failures (including API outage) close the stream.
	renew := func() bool {
		if check == nil || time.Now().Before(expires) {
			return true
		}
		if check(r.Context()) != http.StatusOK {
			_ = write([]byte("event: access-lost\ndata: {}\n\n"))
			return false
		}
		delay := renewalDelay(lease)
		expires = time.Now().Add(delay)
		authTimer.Reset(delay)
		return true
	}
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
		case <-authDue:
			if !renew() {
				return
			}
		case e := <-sub.events:
			if !renew() || r.Context().Err() != nil {
				return
			}
			if err = send(e); err != nil {
				if d.m != nil {
					d.m.sseSendErrors.Inc()
				}
				return
			}
			if d.m != nil {
				d.m.sseEvents.Inc()
			}
		case <-ticker.C:
			if !renew() {
				return
			}
			if err = write([]byte("event: heartbeat\ndata: {}\n\n")); err != nil {
				if d.m != nil {
					d.m.sseSendErrors.Inc()
				}
				return
			}
		}
	}
}

// ListenAddress validates the local TCP port and returns a loopback address.
// Team mode uses a separate explicit TLS listener.
func ListenAddress(port int) (string, error) {
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("dashboard port must be between 1 and 65535")
	}
	return fmt.Sprintf("127.0.0.1:%d", port), nil
}

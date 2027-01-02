package routers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	"github.com/sutantodadang/luncur/internal/metrics"
	uiliveservices "github.com/sutantodadang/luncur/internal/uilive/services"
)

type EventsDependencies struct {
	Subscriptions uiliveservices.SubscriptionService
	Access        authservices.AccessService
	Streams       *metrics.Streams
}

func RegisterEventsRoutes(mux *http.ServeMux, deps EventsDependencies) {
	mux.HandleFunc("GET /v1/native/{namespace}/events", func(w http.ResponseWriter, r *http.Request) {
		ns := r.PathValue("namespace")
		if deps.Access == nil {
			http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
			return
		}
		if _, err := deps.Access.Authorize(r.Context(), r, authservices.Scope{
			Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "watch",
		}); err != nil {
			switch {
			case errors.Is(err, authservices.ErrUnauthenticated):
				http.Error(w, "authentication required", http.StatusUnauthorized)
			case errors.Is(err, authservices.ErrForbidden):
				http.Error(w, "forbidden", http.StatusForbidden)
			default:
				http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		if deps.Subscriptions == nil {
			http.Error(w, "events unavailable", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		events, err := deps.Subscriptions.Subscribe(ctx, ns)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			w.Header().Set("Retry-After", "5")
			http.Error(w, "event stream overloaded", http.StatusTooManyRequests)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		if deps.Streams != nil {
			closeStream := deps.Streams.Open("events")
			defer closeStream()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		write := func(kind string, sequence uint64) bool {
			b, _ := json.Marshal(map[string]any{"kind": kind, "sequence": sequence})
			if _, err := w.Write([]byte("event: " + kind + "\ndata: " + string(b) + "\n\n")); err != nil {
				return false
			}
			flusher.Flush()
			return true
		}
		if !write("sync", 0) {
			return
		}
		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-heartbeat.C:
				if _, err := deps.Access.Authorize(ctx, r, authservices.Scope{
					Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "watch",
				}); err != nil {
					return
				}
				if _, err := w.Write([]byte(": heartbeat\n\n")); err != nil {
					return
				}
				flusher.Flush()
			case notice, ok := <-events:
				if !ok {
					return
				}
				if _, err := deps.Access.Authorize(ctx, r, authservices.Scope{
					Namespace: ns, Group: "luncur.dev", Resource: "applications", Verb: "watch",
				}); err != nil {
					return
				}
				if !write(notice.Kind, notice.Sequence) {
					return
				}
			}
		}
	})
}

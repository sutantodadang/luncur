package server

import (
	"net/http"
	"sync"
)

// NativeHealth separates process life, initial sync, standby membership and
// draining for stateless serving replicas.
type NativeHealth struct {
	mu       sync.RWMutex
	started  bool
	synced   bool
	standby  bool
	draining bool
}

func NewNativeHealth() *NativeHealth {
	return &NativeHealth{started: true, synced: false}
}

func (h *NativeHealth) SetStarted(v bool) {
	h.mu.Lock()
	h.started = v
	h.mu.Unlock()
}

func (h *NativeHealth) SetCacheSynced(v bool) {
	h.mu.Lock()
	h.synced = v
	h.mu.Unlock()
}

func (h *NativeHealth) SetStandby(v bool) {
	h.mu.Lock()
	h.standby = v
	h.mu.Unlock()
}

func (h *NativeHealth) BeginDrain() {
	h.mu.Lock()
	h.draining = true
	h.mu.Unlock()
}

func (h *NativeHealth) Draining() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.draining
}

func (h *NativeHealth) status() (startup, ready bool, reason string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if !h.started {
		return false, false, "starting"
	}
	if h.draining {
		return true, false, "draining"
	}
	if !h.synced {
		return true, false, "cache-not-synced"
	}
	if h.standby {
		return true, true, "standby"
	}
	return true, true, "ready"
}

func (h *NativeHealth) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/livez", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/startupz", func(w http.ResponseWriter, r *http.Request) {
		startup, _, reason := h.status()
		if !startup {
			http.Error(w, reason, http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	readyHandler := func(w http.ResponseWriter, r *http.Request) {
		_, ready, reason := h.status()
		if !ready {
			http.Error(w, reason, http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(reason + "\n"))
	}
	mux.HandleFunc("/readyz", readyHandler)
	mux.HandleFunc("/healthz", readyHandler)
	return mux
}

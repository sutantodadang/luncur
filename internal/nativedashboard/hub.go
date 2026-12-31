package nativedashboard

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

type source struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	State     string `json:"state"`
}

type snapshot struct {
	Rows    []row    `json:"rows"`
	Sources []source `json:"sources"`
}

type sourceState struct {
	value                     source
	synced, connected, failed bool
}

type event struct {
	name string
	data []byte
}

const clientBuffer = 64

type subscriber struct {
	events chan event
	done   chan struct{}
}

// hub orders changes and subscription snapshots under one lock. Each delta is
// encoded once, independent of subscriber count. A slow client is disconnected
// instead of blocking a watch or growing an unbounded queue.
type hub struct {
	mu      sync.Mutex
	rows    map[string]row
	sources map[string]*sourceState
	clients map[*subscriber]bool
	limit   int
	closed  bool
	m       *dashboardMetrics
}

func newHub(sources []source, limit int) *hub {
	return newHubWithMetrics(sources, limit, nil)
}

func newHubWithMetrics(sources []source, limit int, m *dashboardMetrics) *hub {
	h := &hub{rows: make(map[string]row), sources: make(map[string]*sourceState), clients: make(map[*subscriber]bool), limit: limit, m: m}
	for _, s := range sources {
		s.State = "Syncing"
		h.sources[s.Kind] = &sourceState{value: s}
		if m != nil {
			m.sourceSynced.With(s.Kind).Set(0)
			m.sourceConnected.With(s.Kind).Set(0)
			m.sourceFailed.With(s.Kind).Set(0)
		}
	}
	return h
}

func (h *hub) subscribe() (snapshot, *subscriber, bool) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return snapshot{}, nil, false
	}
	if len(h.clients) >= h.limit {
		if h.m != nil {
			h.m.sseRejected.Inc()
		}
		h.mu.Unlock()
		return snapshot{}, nil, false
	}
	s := snapshot{Rows: make([]row, 0, len(h.rows)), Sources: make([]source, 0, len(h.sources))}
	for _, r := range h.rows {
		s.Rows = append(s.Rows, r)
	}
	for _, src := range h.sources {
		s.Sources = append(s.Sources, src.value)
	}
	sub := &subscriber{events: make(chan event, clientBuffer), done: make(chan struct{})}
	h.clients[sub] = true
	if h.m != nil {
		h.m.sseActive.Add(1)
	}
	h.mu.Unlock()
	// Changes after the atomic snapshot are queued while sorting/encoding it.
	sort.Slice(s.Rows, func(i, j int) bool { return s.Rows[i].Key < s.Rows[j].Key })
	sort.Slice(s.Sources, func(i, j int) bool { return s.Sources[i].Kind < s.Sources[j].Kind })
	return s, sub, true
}
func (h *hub) unsubscribe(sub *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if active, ok := h.clients[sub]; ok {
		if active {
			close(sub.done)
			if h.m != nil {
				h.m.sseActive.Add(-1)
			}
		}
		delete(h.clients, sub)
	}
}
func (h *hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for sub, active := range h.clients {
		if active {
			close(sub.done)
			if h.m != nil {
				h.m.sseActive.Add(-1)
			}
			h.clients[sub] = false
		}
	}
}

func (h *hub) broadcast(name string, value any) {
	// All callers hold mu; value consists solely of JSON-safe scalars.
	if len(h.clients) == 0 {
		return
	}
	data, err := json.Marshal(value)
	if err != nil {
		return
	}
	e := event{name: name, data: data}
	for sub, active := range h.clients {
		if !active {
			continue
		}
		select {
		case sub.events <- e:
		default:
			h.clients[sub] = false
			close(sub.done)
			if h.m != nil {
				h.m.sseActive.Add(-1)
				h.m.sseSlow.Inc()
				h.m.sseDropped.Inc()
			}
		}
	}
}
func (h *hub) upsert(r row) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.rows[r.Key] == r {
		return
	}
	h.rows[r.Key] = r
	h.broadcast("upsert", r)
}
func (h *hub) remove(r row) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if old, ok := h.rows[r.Key]; ok && old.UID == r.UID {
		delete(h.rows, r.Key)
		h.broadcast("delete", struct {
			Key string `json:"key"`
			UID string `json:"uid"`
		}{r.Key, r.UID})
	}
}

// updateSource tracks initial sync separately from watch connectivity. A
// disconnected source retains its last known rows but is visibly stale.
func (h *hub) updateSource(kind string, synced, connected, failed *bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sources[kind]
	if s == nil || h.closed {
		return
	}
	if synced != nil {
		s.synced = *synced
	}
	if connected != nil {
		s.connected = *connected
	}
	if failed != nil {
		s.failed = *failed
	}
	state := "Syncing"
	switch {
	case s.failed:
		state = "Unavailable"
	case s.synced && s.connected:
		state = "Watching"
	case s.synced:
		state = "Reconnecting"
	}
	if h.m != nil {
		h.m.sourceSynced.With(kind).Set(boolGauge(s.synced))
		h.m.sourceConnected.With(kind).Set(boolGauge(s.connected))
		h.m.sourceFailed.With(kind).Set(boolGauge(s.failed))
	}
	if s.value.State != state {
		s.value.State = state
		h.broadcast("source", s.value)
	}
}

func boolGauge(v bool) float64 {
	if v {
		return 1
	}
	return 0
}
func (h *hub) ready() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	for _, s := range h.sources {
		if s.value.State != "Watching" {
			return false
		}
	}
	return true
}
func encodeSnapshot(s snapshot) (event, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return event{}, fmt.Errorf("encode dashboard snapshot: %w", err)
	}
	return event{name: "snapshot", data: data}, nil
}

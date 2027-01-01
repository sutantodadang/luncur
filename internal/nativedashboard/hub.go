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
	wire []byte // immutable; io.Writer must not modify the supplied bytes
}

// snapshotFrame owns an immutable copy of exactly one projected watch state.
// The first subscriber sorts and encodes it outside the hub lock; concurrent
// subscribers share that work. Drop the row copy once the immutable frame is
// ready. Watch changes invalidate the hub's pointer, not in-flight snapshots.
type snapshotFrame struct {
	once  sync.Once
	input snapshot
	frame event
	err   error
}

func (s *snapshotFrame) encoded() (event, error) {
	s.once.Do(func() {
		sort.Slice(s.input.Rows, func(i, j int) bool { return s.input.Rows[i].Key < s.input.Rows[j].Key })
		sort.Slice(s.input.Sources, func(i, j int) bool { return s.input.Sources[i].Kind < s.input.Sources[j].Kind })
		s.frame, s.err = encodeEvent("snapshot", s.input)
		s.input = snapshot{}
	})
	return s.frame, s.err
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
	cached  *snapshotFrame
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

func (h *hub) subscribe() (*snapshotFrame, *subscriber, bool) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, nil, false
	}
	if len(h.clients) >= h.limit {
		if h.m != nil {
			h.m.sseRejected.Inc()
		}
		h.mu.Unlock()
		return nil, nil, false
	}
	if h.cached == nil {
		s := snapshot{Rows: make([]row, 0, len(h.rows)), Sources: make([]source, 0, len(h.sources))}
		for _, r := range h.rows {
			s.Rows = append(s.Rows, r)
		}
		for _, src := range h.sources {
			s.Sources = append(s.Sources, src.value)
		}
		h.cached = &snapshotFrame{input: s}
	}
	initial := h.cached
	sub := &subscriber{events: make(chan event, clientBuffer), done: make(chan struct{})}
	h.clients[sub] = true
	if h.m != nil {
		h.m.sseActive.Add(1)
	}
	h.mu.Unlock()
	// Changes after this atomic subscription are queued, even while the
	// initial frame is being encoded or sent by the HTTP handler.
	return initial, sub, true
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
	h.cached = nil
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
	// All callers hold mu and only broadcast observable state changes.
	// Invalidate even when nobody is connected; the next subscriber must
	// snapshot current state. Existing subscribers keep their captured frame.
	h.cached = nil
	if len(h.clients) == 0 {
		return
	}
	e, err := encodeEvent(name, value)
	if err != nil {
		return
	}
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
func encodeEvent(name string, value any) (event, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return event{}, fmt.Errorf("encode dashboard %s: %w", name, err)
	}
	// The complete frame is immutable and shared by every subscriber. JSON
	// marshaling escapes literal line breaks, preserving SSE framing.
	wire := make([]byte, 0, len(name)+len(data)+16)
	wire = append(wire, "event: "...)
	wire = append(wire, name...)
	wire = append(wire, "\ndata: "...)
	wire = append(wire, data...)
	wire = append(wire, '\n', '\n')
	return event{name: name, wire: wire}, nil
}

package metrics

import "sync"

type Streams struct {
	reg      *Registry
	active   *GaugeVec
	total    *CounterVec
	duration *HistogramVec
	dropped  *CounterVec
	mu       sync.Mutex
	opened   map[string]int64
}

func NewStreams(reg *Registry) *Streams {
	s := &Streams{reg: reg, opened: map[string]int64{}}
	if reg != nil {
		s.active = reg.GaugeVec("luncur_streams_active", "Active SSE streams by fixed kind.", "kind")
		s.total = reg.CounterVec("luncur_streams_total", "Stream connections by fixed kind.", "kind")
		s.duration = reg.HistogramVec("luncur_stream_duration_seconds", "Stream duration by fixed kind.", nil, "kind")
		s.dropped = reg.CounterVec("luncur_stream_events_dropped_total", "Dropped or coalesced stream events by fixed kind.", "kind")
	}
	return s
}

func streamKind(kind string) string {
	switch kind {
	case "logs", "dashboard", "events", "other":
		return kind
	default:
		return "other"
	}
}

func (s *Streams) Open(kind string) func() {
	k := streamKind(kind)
	if s == nil {
		return func() {}
	}
	if s.reg != nil {
		s.active.With(k).Add(1)
		s.total.With(k).Inc()
	}
	s.mu.Lock()
	s.opened[k]++
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			if s.reg != nil {
				s.active.With(k).Add(-1)
			}
			s.mu.Lock()
			if s.opened[k] > 0 {
				s.opened[k]--
			}
			s.mu.Unlock()
		})
	}
}

func (s *Streams) Dropped(kind string, n uint64) {
	if s == nil || s.reg == nil || n == 0 {
		return
	}
	s.dropped.With(streamKind(kind)).Add(n)
}

func (s *Streams) Reconnect(kind string) {
	if s == nil || s.reg == nil {
		return
	}
	// Reconnections are counted as stream opens; this hook is kept explicit.
	s.total.With(streamKind(kind)).Inc()
}

// Package metrics implements a small Prometheus text-format registry for the
// native runtime. Cardinality is bounded by callers passing only fixed enums;
// no resource names, namespaces, users, URLs or arbitrary request paths are
// accepted as label values.
package metrics

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultBuckets covers short reconciles up to slow Kubernetes API calls.
var DefaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// Registry owns named metric families and renders them on scrape.
type Registry struct {
	mu       sync.Mutex
	families map[string]family
	started  time.Time
}

type family interface {
	name() string
	write(w *bytes.Buffer)
}

// NewRegistry creates an empty registry with a fresh process start time.
func NewRegistry() *Registry {
	return &Registry{families: make(map[string]family), started: time.Now()}
}

// Counter is a monotonically increasing value.
type Counter struct{ v atomic.Uint64 }

func (c *Counter) Inc()             { c.v.Add(1) }
func (c *Counter) Add(delta uint64) { c.v.Add(delta) }
func (c *Counter) Value() uint64    { return c.v.Load() }

type counterFamily struct {
	n, h string
	v    *Counter
}

func (f counterFamily) name() string { return f.n }
func (f counterFamily) write(w *bytes.Buffer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n%s %d\n", f.n, escapeHelp(f.h), f.n, f.n, f.v.Value())
}

// CounterVec is a labeled counter family.
type CounterVec struct {
	n, h  string
	names []string
	mu    sync.RWMutex
	m     map[string]*Counter
}

func (v *CounterVec) With(values ...string) *Counter {
	key := v.key(values)
	v.mu.RLock()
	c, ok := v.m[key]
	v.mu.RUnlock()
	if ok {
		return c
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if c, ok = v.m[key]; ok {
		return c
	}
	c = &Counter{}
	v.m[key] = c
	return c
}

func (v *CounterVec) key(values []string) string {
	if len(values) != len(v.names) {
		panic(fmt.Sprintf("metrics: %s expects %d label values, got %d", v.n, len(v.names), len(values)))
	}
	return strings.Join(values, "\xff")
}

func (v *CounterVec) name() string { return v.n }
func (v *CounterVec) write(w *bytes.Buffer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", v.n, escapeHelp(v.h), v.n)
	v.mu.RLock()
	keys := make([]string, 0, len(v.m))
	for k := range v.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s%s %d\n", v.n, labels(v.names, strings.Split(k, "\xff")), v.m[k].Value())
	}
	v.mu.RUnlock()
}

// Gauge is a value that can go up and down.
type Gauge struct{ bits atomic.Uint64 }

func (g *Gauge) Set(v float64)     { g.bits.Store(math.Float64bits(v)) }
func (g *Gauge) Add(delta float64) { addFloat(&g.bits, delta) }
func (g *Gauge) Value() float64    { return math.Float64frombits(g.bits.Load()) }

type gaugeFamily struct {
	n, h string
	v    *Gauge
}

func (f gaugeFamily) name() string { return f.n }
func (f gaugeFamily) write(w *bytes.Buffer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s %s\n", f.n, escapeHelp(f.h), f.n, f.n, formatFloat(f.v.Value()))
}

// GaugeVec is a labeled gauge family.
type GaugeVec struct {
	n, h  string
	names []string
	mu    sync.RWMutex
	m     map[string]*Gauge
}

func (v *GaugeVec) With(values ...string) *Gauge {
	key := v.key(values)
	v.mu.RLock()
	g, ok := v.m[key]
	v.mu.RUnlock()
	if ok {
		return g
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if g, ok = v.m[key]; ok {
		return g
	}
	g = &Gauge{}
	v.m[key] = g
	return g
}

func (v *GaugeVec) key(values []string) string {
	if len(values) != len(v.names) {
		panic(fmt.Sprintf("metrics: %s expects %d label values, got %d", v.n, len(v.names), len(values)))
	}
	return strings.Join(values, "\xff")
}

func (v *GaugeVec) name() string { return v.n }
func (v *GaugeVec) write(w *bytes.Buffer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n", v.n, escapeHelp(v.h), v.n)
	v.mu.RLock()
	keys := make([]string, 0, len(v.m))
	for k := range v.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s%s %s\n", v.n, labels(v.names, strings.Split(k, "\xff")), formatFloat(v.m[k].Value()))
	}
	v.mu.RUnlock()
}

// Histogram observes a bounded distribution.
type Histogram struct {
	bounds  []float64
	buckets []atomic.Uint64
	sum     atomic.Uint64
	count   atomic.Uint64
}

func newHistogram(bounds []float64) *Histogram {
	if len(bounds) == 0 {
		panic("metrics: histogram needs at least one bucket bound")
	}
	for i, b := range bounds {
		if math.IsNaN(b) || math.IsInf(b, 0) || (i > 0 && b <= bounds[i-1]) {
			panic("metrics: histogram bounds must be finite and strictly increasing")
		}
	}
	return &Histogram{bounds: bounds, buckets: make([]atomic.Uint64, len(bounds))}
}

func (h *Histogram) Observe(v float64) {
	if math.IsNaN(v) {
		return
	}
	idx := sort.Search(len(h.bounds), func(i int) bool { return v <= h.bounds[i] })
	if idx < len(h.buckets) {
		h.buckets[idx].Add(1)
	}
	h.count.Add(1)
	addFloat(&h.sum, v)
}

type histogramFamily struct {
	n, h   string
	bounds []float64
	v      *Histogram
}

func (f histogramFamily) name() string { return f.n }
func (f histogramFamily) write(w *bytes.Buffer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", f.n, escapeHelp(f.h), f.n)
	writeHistogram(w, f.n, f.bounds, f.v, nil, nil)
}

type HistogramVec struct {
	n, h   string
	names  []string
	bounds []float64
	mu     sync.RWMutex
	m      map[string]*Histogram
}

func (v *HistogramVec) With(values ...string) *Histogram {
	key := v.key(values)
	v.mu.RLock()
	h, ok := v.m[key]
	v.mu.RUnlock()
	if ok {
		return h
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if h, ok = v.m[key]; ok {
		return h
	}
	h = newHistogram(v.bounds)
	v.m[key] = h
	return h
}

func (v *HistogramVec) key(values []string) string {
	if len(values) != len(v.names) {
		panic(fmt.Sprintf("metrics: %s expects %d label values, got %d", v.n, len(v.names), len(values)))
	}
	return strings.Join(values, "\xff")
}

func (v *HistogramVec) name() string { return v.n }
func (v *HistogramVec) write(w *bytes.Buffer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", v.n, escapeHelp(v.h), v.n)
	v.mu.RLock()
	keys := make([]string, 0, len(v.m))
	for k := range v.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		writeHistogram(w, v.n, v.bounds, v.m[k], v.names, strings.Split(k, "\xff"))
	}
	v.mu.RUnlock()
}

func writeHistogram(w *bytes.Buffer, name string, bounds []float64, h *Histogram, labelNames, labelValues []string) {
	cumulative := uint64(0)
	for i, b := range bounds {
		cumulative += h.buckets[i].Load()
		fmt.Fprintf(w, "%s_bucket%s %d\n", name, labelsWith(labelNames, labelValues, "le", formatFloat(b)), cumulative)
	}
	total := h.count.Load()
	fmt.Fprintf(w, "%s_bucket%s %d\n", name, labelsWith(labelNames, labelValues, "le", "+Inf"), total)
	fmt.Fprintf(w, "%s_sum%s %s\n", name, labels(labelNames, labelValues), formatFloat(math.Float64frombits(h.sum.Load())))
	fmt.Fprintf(w, "%s_count%s %d\n", name, labels(labelNames, labelValues), total)
}

func (r *Registry) getOrRegister(name string, makeFamily func() family) family {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.families[name]; ok {
		return existing
	}
	f := makeFamily()
	r.families[name] = f
	return f
}

// Counter registers an unlabeled counter. Re-registering the same family
// returns the existing instance so shared registries stay healthy.
func (r *Registry) Counter(name, help string) *Counter {
	f := r.getOrRegister(name, func() family { return counterFamily{n: name, h: help, v: &Counter{}} })
	if cf, ok := f.(counterFamily); ok {
		return cf.v
	}
	panic("metrics: metric name " + name + " already registered with another type")
}

// CounterVec registers a labeled counter family.
func (r *Registry) CounterVec(name, help string, labelNames ...string) *CounterVec {
	makeFamily := func() family {
		return &CounterVec{n: name, h: help, names: labelNames, m: make(map[string]*Counter)}
	}
	f := r.getOrRegister(name, makeFamily)
	if v, ok := f.(*CounterVec); ok {
		return v
	}
	panic("metrics: metric name " + name + " already registered with another type")
}

// Gauge registers an unlabeled gauge.
func (r *Registry) Gauge(name, help string) *Gauge {
	f := r.getOrRegister(name, func() family { return gaugeFamily{n: name, h: help, v: &Gauge{}} })
	if gf, ok := f.(gaugeFamily); ok {
		return gf.v
	}
	panic("metrics: metric name " + name + " already registered with another type")
}

// GaugeVec registers a labeled gauge family.
func (r *Registry) GaugeVec(name, help string, labelNames ...string) *GaugeVec {
	makeFamily := func() family {
		return &GaugeVec{n: name, h: help, names: labelNames, m: make(map[string]*Gauge)}
	}
	f := r.getOrRegister(name, makeFamily)
	if v, ok := f.(*GaugeVec); ok {
		return v
	}
	panic("metrics: metric name " + name + " already registered with another type")
}

// Histogram registers an unlabeled histogram. Nil bounds use DefaultBuckets.
func (r *Registry) Histogram(name, help string, bounds []float64) *Histogram {
	if bounds == nil {
		bounds = DefaultBuckets
	}
	f := r.getOrRegister(name, func() family {
		return histogramFamily{n: name, h: help, bounds: bounds, v: newHistogram(bounds)}
	})
	if hf, ok := f.(histogramFamily); ok {
		return hf.v
	}
	panic("metrics: metric name " + name + " already registered with another type")
}

// HistogramVec registers a labeled histogram family. Nil bounds use DefaultBuckets.
func (r *Registry) HistogramVec(name, help string, bounds []float64, labelNames ...string) *HistogramVec {
	if bounds == nil {
		bounds = DefaultBuckets
	}
	makeFamily := func() family {
		return &HistogramVec{n: name, h: help, names: labelNames, bounds: bounds, m: make(map[string]*Histogram)}
	}
	f := r.getOrRegister(name, makeFamily)
	if v, ok := f.(*HistogramVec); ok {
		return v
	}
	panic("metrics: metric name " + name + " already registered with another type")
}

// Handler renders the registry plus runtime and process metrics.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var buf bytes.Buffer
		r.mu.Lock()
		families := make([]family, 0, len(r.families))
		for _, f := range r.families {
			families = append(families, f)
		}
		r.mu.Unlock()
		sort.Slice(families, func(i, j int) bool { return families[i].name() < families[j].name() })
		for _, f := range families {
			f.write(&buf)
		}
		writeRuntimeMetrics(&buf, r.started)
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(buf.Bytes())
	})
}

func writeRuntimeMetrics(w io.Writer, started time.Time) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Fprintf(w, "# HELP go_goroutines Number of goroutines that currently exist.\n# TYPE go_goroutines gauge\ngo_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(w, "# HELP go_memstats_alloc_bytes Number of allocated heap bytes.\n# TYPE go_memstats_alloc_bytes gauge\ngo_memstats_alloc_bytes %d\n", ms.Alloc)
	fmt.Fprintf(w, "# HELP go_memstats_sys_bytes Total bytes obtained from the OS.\n# TYPE go_memstats_sys_bytes gauge\ngo_memstats_sys_bytes %d\n", ms.Sys)
	fmt.Fprintf(w, "# HELP go_memstats_heap_inuse_bytes Heap bytes in use.\n# TYPE go_memstats_heap_inuse_bytes gauge\ngo_memstats_heap_inuse_bytes %d\n", ms.HeapInuse)
	fmt.Fprintf(w, "# HELP process_start_time_seconds Start time of the process since unix epoch in seconds.\n# TYPE process_start_time_seconds gauge\nprocess_start_time_seconds %s\n", formatFloat(float64(started.UnixNano())/1e9))
	writeProcMetrics(w)
}

// Linux-only /proc readers omit metrics cleanly on other platforms.
func writeProcMetrics(w io.Writer) {
	if rss, ok := residentMemoryBytes(); ok {
		fmt.Fprintf(w, "# HELP process_resident_memory_bytes Resident memory size in bytes.\n# TYPE process_resident_memory_bytes gauge\nprocess_resident_memory_bytes %d\n", rss)
	}
	if cpu, ok := cpuSeconds(); ok {
		fmt.Fprintf(w, "# HELP process_cpu_seconds_total Total user and system CPU time spent in seconds.\n# TYPE process_cpu_seconds_total counter\nprocess_cpu_seconds_total %s\n", formatFloat(cpu))
	}
}

func residentMemoryBytes() (uint64, bool) {
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0, false
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return pages * uint64(os.Getpagesize()), true
}

func cpuSeconds() (float64, bool) {
	raw, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0, false
	}
	// Field 2 (comm) may contain spaces and parentheses; split after its last ')'.
	i := strings.LastIndexByte(string(raw), ')')
	if i < 0 || i+2 >= len(raw) {
		return 0, false
	}
	fields := strings.Fields(string(raw[i+1:]))
	// fields[0] is field 3 (state); utime/stime are fields 14 and 15.
	if len(fields) < 13 {
		return 0, false
	}
	utime, err1 := strconv.ParseUint(fields[11], 10, 64)
	stime, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	// Linux USER_HZ is 100 on supported architectures.
	return float64(utime+stime) / 100, true
}

func addFloat(a *atomic.Uint64, delta float64) {
	if math.IsNaN(delta) || math.IsInf(delta, 0) {
		return
	}
	for {
		old := a.Load()
		next := math.Float64bits(math.Float64frombits(old) + delta)
		if a.CompareAndSwap(old, next) {
			return
		}
	}
}

func formatFloat(v float64) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	if math.IsInf(v, -1) {
		return "-Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func labels(names, values []string) string {
	return labelsWith(names, values, "", "")
}

func labelsWith(names, values []string, extraName, extraValue string) string {
	if len(names) == 0 && extraName == "" {
		return ""
	}
	var b strings.Builder
	b.WriteByte('{')
	first := true
	for i, n := range names {
		if !first {
			b.WriteByte(',')
		}
		first = false
		fmt.Fprintf(&b, `%s="%s"`, n, escapeLabel(values[i]))
	}
	if extraName != "" {
		if !first {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `%s="%s"`, extraName, escapeLabel(extraValue))
	}
	b.WriteByte('}')
	return b.String()
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }

func escapeHelp(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s)
}

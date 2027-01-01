package metrics

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/client-go/rest"
)

func scrape(t *testing.T, reg *Registry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("unexpected content type %q", ct)
	}
	return rec.Body.String()
}

func TestRegistryExposition(t *testing.T) {
	reg := NewRegistry()
	c := reg.Counter("luncur_requests_total", "Requests handled.")
	c.Inc()
	c.Add(2)
	cv := reg.CounterVec("luncur_labeled_total", "With labels.", "result", "kind")
	cv.With("ok", `a"b\c`).Inc()
	g := reg.Gauge("luncur_depth", "Current depth.")
	g.Set(3)
	g.Add(-1)
	gv := reg.GaugeVec("luncur_source", "Source gauge.", "source")
	gv.With("applications").Set(1)
	h := reg.Histogram("luncur_latency_seconds", "Latency.", []float64{0.05, 0.3, 0.5})
	h.Observe(0.25)
	h.Observe(0.5)
	hv := reg.HistogramVec("luncur_vec_latency_seconds", "Vector latency.", []float64{1}, "method")
	hv.With("GET").Observe(2)

	text := scrape(t, reg)
	for _, want := range []string{
		"# HELP luncur_requests_total Requests handled.\n# TYPE luncur_requests_total counter\nluncur_requests_total 3\n",
		`luncur_labeled_total{result="ok",kind="a\"b\\c"} 1`,
		"# TYPE luncur_depth gauge\nluncur_depth 2\n",
		`luncur_source{source="applications"} 1`,
		"# TYPE luncur_latency_seconds histogram\n",
		`luncur_latency_seconds_bucket{le="0.05"} 0`,
		`luncur_latency_seconds_bucket{le="0.3"} 1`,
		`luncur_latency_seconds_bucket{le="0.5"} 2`,
		`luncur_latency_seconds_bucket{le="+Inf"} 2`,
		`luncur_latency_seconds_sum 0.75`,
		`luncur_latency_seconds_count 2`,
		`luncur_vec_latency_seconds_bucket{method="GET",le="1"} 0`,
		`luncur_vec_latency_seconds_bucket{method="GET",le="+Inf"} 1`,
		"go_goroutines ",
		"process_start_time_seconds ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if !strings.Contains(text, "# HELP go_goroutines") {
		t.Errorf("missing runtime metrics in:\n%s", text)
	}
}

func TestRegistryRejectsUnsupportedMethod(t *testing.T) {
	rec := httptest.NewRecorder()
	NewRegistry().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/metrics", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status=%d", rec.Code)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestInstrumentRestConfig(t *testing.T) {
	reg := NewRegistry()
	cfg := &rest.Config{}
	InstrumentRestConfig(cfg, reg)
	rt := cfg.WrapTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/ok":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "/throttled":
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(""))}, nil
		default:
			return nil, errors.New("boom")
		}
	}))
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "https://cluster/ok", nil),
		httptest.NewRequest(http.MethodGet, "https://cluster/throttled", nil),
		httptest.NewRequest(http.MethodGet, "https://cluster/ok?watch=true", nil),
		httptest.NewRequest(http.MethodPatch, "https://cluster/fail", nil),
	} {
		resp, err := rt.RoundTrip(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err != nil && req.URL.Path != "/fail" {
			t.Fatal(err)
		}
	}
	text := scrape(t, reg)
	for _, want := range []string{
		`luncur_kubernetes_api_requests_total{method="GET",result="success"} 2`,
		`luncur_kubernetes_api_requests_total{method="GET",result="throttled"} 1`,
		`luncur_kubernetes_api_requests_total{method="PATCH",result="error"} 1`,
		`luncur_kubernetes_api_request_duration_seconds_count{method="GET"} 2`,
		`luncur_kubernetes_api_request_duration_seconds_count{method="PATCH"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestControllerMetrics(t *testing.T) {
	reg := NewRegistry()
	m := NewControllerMetrics(reg, "operator")
	m.Reconcile("success", 0)
	m.WorkqueueProcess(0)
	m.SetQueueDepth(2)
	m.InformerSynced(0)
	m.WatchError()
	m.Deployment("succeeded", 0)
	m.Build("failed", 0)
	text := scrape(t, reg)
	for _, want := range []string{
		`luncur_reconcile_total{controller="operator",result="success"} 1`,
		`luncur_reconcile_duration_seconds_count{controller="operator"} 1`,
		`luncur_workqueue_depth{controller="operator"} 2`,
		`luncur_informer_synced{controller="operator"} 1`,
		`luncur_watch_errors_total{controller="operator"} 1`,
		`luncur_deployments_total{result="succeeded"} 1`,
		`luncur_builds_total{result="failed"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

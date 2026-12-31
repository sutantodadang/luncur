package nativedashboard

import (
	"net/http"
	"time"

	"github.com/sutantodadang/luncur/internal/metrics"
)

type dashboardMetrics struct {
	reg              *metrics.Registry
	httpRequests     *metrics.CounterVec
	httpDuration     *metrics.HistogramVec
	sseActive        *metrics.Gauge
	sseConnections   *metrics.Counter
	sseReconnects    *metrics.Counter
	sseRejected      *metrics.Counter
	sseDuration      *metrics.Histogram
	sseEvents        *metrics.Counter
	sseSlow          *metrics.Counter
	sseDropped       *metrics.Counter
	sseSendErrors    *metrics.Counter
	sourceSynced     *metrics.GaugeVec
	sourceConnected  *metrics.GaugeVec
	sourceFailed     *metrics.GaugeVec
	watchErrors      *metrics.CounterVec
	watchConnections *metrics.CounterVec
}

func newDashboardMetrics(reg *metrics.Registry) *dashboardMetrics {
	return &dashboardMetrics{
		reg:              reg,
		httpRequests:     reg.CounterVec("luncur_http_requests_total", "Dashboard HTTP requests by method, route pattern and status class.", "method", "route", "status"),
		httpDuration:     reg.HistogramVec("luncur_http_request_duration_seconds", "Dashboard HTTP request duration excluding long-lived SSE streams.", []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}, "method", "route"),
		sseActive:        reg.Gauge("luncur_sse_active_connections", "Currently connected SSE clients."),
		sseConnections:   reg.Counter("luncur_sse_connections_total", "Accepted SSE connections."),
		sseReconnects:    reg.Counter("luncur_sse_reconnects_total", "SSE connections opened after a client-side reconnect."),
		sseRejected:      reg.Counter("luncur_sse_rejected_total", "SSE connections rejected because the per-replica client limit was reached."),
		sseDuration:      reg.Histogram("luncur_sse_connection_duration_seconds", "SSE connection lifetime from subscription to close.", []float64{1, 5, 15, 30, 60, 300, 900, 3600}),
		sseEvents:        reg.Counter("luncur_sse_events_sent_total", "SSE data events written to clients."),
		sseSlow:          reg.Counter("luncur_sse_slow_consumers_total", "SSE clients disconnected because their bounded event buffer filled."),
		sseDropped:       reg.Counter("luncur_sse_dropped_events_total", "Events dropped when a slow SSE client buffer filled."),
		sseSendErrors:    reg.Counter("luncur_sse_send_errors_total", "SSE write or flush failures."),
		sourceSynced:     reg.GaugeVec("luncur_informer_synced", "Whether a watched resource source completed initial sync (1 yes, 0 no).", "source"),
		sourceConnected:  reg.GaugeVec("luncur_watch_connected", "Whether a watch is currently connected for the source (1 yes, 0 no).", "source"),
		sourceFailed:     reg.GaugeVec("luncur_watch_failed", "Whether the last watch operation failed for the source (1 yes, 0 no).", "source"),
		watchErrors:      reg.CounterVec("luncur_watch_errors_total", "Watch or list failures by source.", "source"),
		watchConnections: reg.CounterVec("luncur_watch_connections_total", "Established watches by source, including reconnects.", "source"),
	}
}

func (m *dashboardMetrics) wrapHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		elapsed := time.Since(start).Seconds()
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		method := httpMethod(r.Method)
		m.httpRequests.With(method, route, statusClass(sw.status)).Inc()
		if route != "GET /events" {
			m.httpDuration.With(method, route).Observe(elapsed)
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func httpMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

func statusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	case code >= 200:
		return "2xx"
	default:
		return "1xx"
	}
}

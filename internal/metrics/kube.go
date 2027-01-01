package metrics

import (
	"net/http"
	"time"

	"k8s.io/client-go/rest"
)

// InstrumentRestConfig wraps the Kubernetes REST transport, recording request
// latency, throttling and failures. Watch requests are counted but excluded
// from the latency histogram because their duration is the watch lifetime.
func InstrumentRestConfig(cfg *rest.Config, reg *Registry) {
	requests := reg.CounterVec("luncur_kubernetes_api_requests_total", "Kubernetes API requests by HTTP method and result.", "method", "result")
	duration := reg.HistogramVec("luncur_kubernetes_api_request_duration_seconds", "Non-watch Kubernetes API request duration by HTTP method.", []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}, "method")
	wrap := func(rt http.RoundTripper) http.RoundTripper {
		return &instrumentedTransport{base: rt, requests: requests, duration: duration}
	}
	previous := cfg.WrapTransport
	cfg.WrapTransport = func(rt http.RoundTripper) http.RoundTripper {
		if previous != nil {
			rt = previous(rt)
		}
		return wrap(rt)
	}
}

type instrumentedTransport struct {
	base     http.RoundTripper
	requests *CounterVec
	duration *HistogramVec
}

func (t *instrumentedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.base.RoundTrip(req)
	elapsed := time.Since(start).Seconds()
	method := boundedMethod(req.Method)
	if err != nil {
		t.requests.With(method, "error").Inc()
		if !isWatch(req) {
			t.duration.With(method).Observe(elapsed)
		}
		return nil, err
	}
	result := "success"
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		result = "throttled"
	case resp.StatusCode >= 500:
		result = "server_error"
	case resp.StatusCode >= 400:
		result = "client_error"
	}
	t.requests.With(method, result).Inc()
	if !isWatch(req) {
		t.duration.With(method).Observe(elapsed)
	}
	return resp, nil
}

func isWatch(req *http.Request) bool {
	return req.URL != nil && req.URL.Query().Get("watch") == "true"
}

func boundedMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

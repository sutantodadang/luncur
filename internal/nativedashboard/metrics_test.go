package nativedashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativebuild"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestNativeDashboardMetrics(t *testing.T) {
	reg := metrics.NewRegistry()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		native.ApplicationGVR: "ApplicationList", native.ReleaseGVR: "ReleaseList", nativebuild.BuildGVR: "BuildList", deploymentGVR: "DeploymentList",
	})
	d, err := NewWithMetrics(client, Config{Namespace: "apps", MaxClients: 2}, reg)
	if err != nil {
		t.Fatal(err)
	}
	h := newHubWithMetrics([]source{{Kind: applications, Namespace: "apps"}}, 1, d.m)
	defer h.close()
	h.updateSource(applications, boolPtr(true), boolPtr(true), boolPtr(false))
	_, sub, ok := h.subscribe()
	if !ok {
		t.Fatal("subscribe failed")
	}
	if _, _, ok = h.subscribe(); ok {
		t.Fatal("limit not enforced")
	}
	r := row{Key: "applications/apps/web", Kind: applications, Namespace: "apps", Name: "web", UID: "uid", Phase: "Pending"}
	for i := 0; i < clientBuffer+2; i++ {
		r.Phase = fmt.Sprintf("phase-%d", i)
		h.upsert(r)
	}
	h.unsubscribe(sub)

	srv := httptest.NewServer(d.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("root status %d", resp.StatusCode)
	}
	ctx, cancel := context.WithCancel(t.Context())
	stream := openEvents(t, ctx, srv.URL)
	if e := stream.next(t); e.name != "snapshot" {
		t.Fatalf("expected snapshot, got %+v", e)
	}
	d.hub.upsert(row{Key: "applications/apps/web", Kind: applications, Namespace: "apps", Name: "web", UID: "uid", Phase: "Ready"})
	if e := stream.next(t); e.name != "upsert" {
		t.Fatalf("expected upsert, got %+v", e)
	}
	text := ""
	deadline := time.Now().Add(2 * time.Second)
	var rec *httptest.ResponseRecorder
	for {
		rec = httptest.NewRecorder()
		d.Metrics().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("metrics status %d", rec.Code)
		}
		text = rec.Body.String()
		if strings.Contains(text, "luncur_sse_events_sent_total 1") &&
			strings.Contains(text, `luncur_http_requests_total{method="GET",route="GET /{$}",status="2xx"} 1`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("event counter not observed:\n%s", text)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{
		`luncur_sse_active_connections 1`,
		`luncur_sse_connections_total 1`,
		`luncur_sse_rejected_total 1`,
		`luncur_sse_slow_consumers_total 1`,
		`luncur_sse_dropped_events_total 1`,
		`luncur_sse_events_sent_total 1`,
		`luncur_informer_synced{source="applications"} 1`,
		`luncur_watch_connected{source="applications"} 1`,
		`luncur_http_requests_total{method="GET",route="GET /{$}",status="2xx"} 1`,
		`luncur_http_request_duration_seconds_count{method="GET",route="GET /{$}"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	cancel()
	deadline = time.Now().Add(2 * time.Second)
	for {
		rec = httptest.NewRecorder()
		d.Metrics().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if strings.Contains(rec.Body.String(), "luncur_sse_active_connections 0") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("active connections did not drop:\n%s", rec.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	ctx2, cancel2 := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx2, http.MethodGet, srv.URL+"/events?reconnect=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	cancel2()
	deadline = time.Now().Add(2 * time.Second)
	for {
		rec = httptest.NewRecorder()
		d.Metrics().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		text = rec.Body.String()
		if strings.Contains(text, "luncur_sse_active_connections 0") && strings.Contains(text, "luncur_sse_connections_total 2") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reconnect metrics not recorded:\n%s", text)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(text, "luncur_sse_reconnects_total 1") {
		t.Fatalf("missing reconnect metric:\n%s", text)
	}
}

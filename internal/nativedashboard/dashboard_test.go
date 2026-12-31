package nativedashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativebuild"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic/fake"
)

var deploymentGVR = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}

func object(api, kind, namespace, name string, spec, status map[string]any) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": api, "kind": kind, "metadata": map[string]any{"name": name, "namespace": namespace, "uid": namespace + "-" + name, "generation": int64(1), "resourceVersion": "1", "annotations": map[string]any{"private": "NEVER_SEND_RAW_DATA"}}, "spec": spec}}
	if status != nil {
		o.Object["status"] = status
	}
	return o
}
func appObject(namespace, name, phase string) *unstructured.Unstructured {
	return object(native.APIVersion, native.Kind, namespace, name, map[string]any{"image": "registry.example.com/a@sha256:" + strings.Repeat("f", 64), "secretRefs": []any{"NEVER_SEND_RAW_DATA"}}, map[string]any{"phase": phase, "observedGeneration": int64(1), "desiredReplicas": int64(2), "availableReplicas": int64(1), "message": "NEVER_SEND_RAW_DATA"})
}
func deploymentObject(name string, owned bool) *unstructured.Unstructured {
	dep := object("apps/v1", "Deployment", "apps", name, map[string]any{"replicas": int64(2), "template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "app", "image": "registry.example.com/app:v2", "env": []any{map[string]any{"name": "PASSWORD", "value": "NEVER_SEND_RAW_DATA"}}}}}}}, map[string]any{"observedGeneration": int64(1), "availableReplicas": int64(2), "updatedReplicas": int64(2), "replicas": int64(2)})
	dep.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "luncur-native"})
	if owned {
		yes := true
		dep.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: native.APIVersion, Kind: native.Kind, Name: "web", UID: "apps-web", Controller: &yes}})
	}
	return dep
}
func TestNativeDashboardProjection(t *testing.T) {
	app := appObject("apps", "web", "Ready")
	p := project(applications, app)
	if p.Row.Phase != "Ready" || p.Row.Desired != 2 || !p.Row.ReplicasKnown {
		t.Fatalf("%+v", p.Row)
	}
	data, err := json.Marshal(p)
	if err != nil || strings.Contains(string(data), "NEVER_SEND_RAW_DATA") {
		t.Fatalf("raw projection leaked: %s %v", data, err)
	}
	app.SetGeneration(2)
	if r := project(applications, app).Row; r.Phase != "Progressing" || r.ReplicasKnown {
		t.Fatalf("stale status shown current: %+v", r)
	}
	dep := project(deployments, deploymentObject("native-web", true))
	if dep.Row.Phase != "Ready" || dep.Row.Owner != "web" || dep.Row.Image != "registry.example.com/app:v2" {
		t.Fatalf("%+v", dep.Row)
	}
	data, err = json.Marshal(dep)
	if err != nil || strings.Contains(string(data), "NEVER_SEND_RAW_DATA") {
		t.Fatalf("deployment leaked: %s %v", data, err)
	}
	if r := project(deployments, deploymentObject("foreign", false)).Row; r.Key != "" {
		t.Fatalf("foreign job projected: %+v", r)
	}
}

func recv(t *testing.T, sub *subscriber) event {
	t.Helper()
	select {
	case e := <-sub.events:
		return e
	case <-time.After(time.Second):
		t.Fatal("missing event")
		return event{}
	}
}
func TestNativeDashboardHubBoundedAndAtomic(t *testing.T) {
	h := newHub([]source{{Kind: applications, Namespace: "apps"}}, 2)
	defer h.close()
	r := row{Key: "applications/apps/web", Kind: applications, Namespace: "apps", Name: "web", UID: "first", Phase: "Pending"}
	h.upsert(r)
	initial, slow, ok := h.subscribe()
	if !ok {
		t.Fatal("subscription failed")
	}
	s := decodeSnapshot(t, initial)
	if len(s.Rows) != 1 || s.Rows[0] != r {
		t.Fatal("bad snapshot")
	}
	_, fast, ok := h.subscribe()
	if !ok {
		t.Fatal("second subscription failed")
	}
	if _, _, ok = h.subscribe(); ok {
		t.Fatal("unbounded clients")
	}
	for i := 0; i < clientBuffer+2; i++ {
		r.Phase = fmt.Sprintf("phase-%d", i)
		h.upsert(r)
		if e := recv(t, fast); e.name != "upsert" {
			t.Fatalf("%+v", e)
		}
	}
	select {
	case <-slow.done:
	default:
		t.Fatal("slow client not disconnected")
	}
	if _, _, ok = h.subscribe(); ok {
		t.Fatal("evicted but blocked write did not count toward active limit")
	}
	h.unsubscribe(slow)
	initial, reconnected, ok := h.subscribe()
	if !ok {
		t.Fatal("reconnect failed")
	}
	s = decodeSnapshot(t, initial)
	if len(s.Rows) != 1 || s.Rows[0] != r {
		t.Fatalf("reconnect snapshot %+v", s)
	}
	h.upsert(r) // unchanged projection emits no event
	select {
	case e := <-fast.events:
		t.Fatalf("duplicate delta %+v", e)
	default:
	}
	old := r
	r.UID = "new"
	h.upsert(r)
	recv(t, fast)
	recv(t, reconnected)
	h.remove(old)
	select {
	case e := <-fast.events:
		t.Fatalf("stale delete %+v", e)
	default:
	}
	h.remove(r)
	if e := recv(t, fast); e.name != "delete" {
		t.Fatalf("%+v", e)
	}
	h.unsubscribe(fast)
	h.unsubscribe(reconnected)
}

type eventReader struct {
	scanner  *bufio.Scanner
	response *http.Response
}

func openEvents(t *testing.T, ctx context.Context, url string) *eventReader {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("stream status %d", resp.StatusCode)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 4096), 4<<20)
	return &eventReader{scanner: sc, response: resp}
}

type receivedEvent struct {
	name string
	data []byte
}

func (s *eventReader) next(t *testing.T) receivedEvent {
	t.Helper()
	var e receivedEvent
	for s.scanner.Scan() {
		line := s.scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			e.name = strings.TrimPrefix(line, "event: ")
		}
		if strings.HasPrefix(line, "data: ") {
			e.data = []byte(strings.TrimPrefix(line, "data: "))
		}
		if line == "" && e.name != "" {
			return e
		}
	}
	t.Fatalf("stream ended: %v", s.scanner.Err())
	return receivedEvent{}
}
func (s *eventReader) await(t *testing.T, name string, match func([]byte) bool) []byte {
	t.Helper()
	for {
		e := s.next(t)
		if strings.Contains(string(e.data), "NEVER_SEND_RAW_DATA") {
			t.Fatal("raw object reached SSE")
		}
		if e.name == name && match(e.data) {
			return e.data
		}
	}
}

func TestNativeDashboardWatchAndSSE(t *testing.T) {
	app := appObject("apps", "web", "Progressing")
	build := object(native.APIVersion, nativebuild.Kind, "builds", "image", map[string]any{"commit": strings.Repeat("a", 40)}, map[string]any{"phase": "Running", "observedGeneration": int64(1)})
	release := object(native.APIVersion, native.ReleaseKind, "apps", "release", map[string]any{"image": "registry.example.com/app@sha256:" + strings.Repeat("a", 64)}, nil)
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{native.ApplicationGVR: "ApplicationList", native.ReleaseGVR: "ReleaseList", nativebuild.BuildGVR: "BuildList", deploymentGVR: "DeploymentList"}, app, appObject("other", "private", "Ready"), build, release, deploymentObject("native-web", true), deploymentObject("foreign", false))
	d, err := New(client, Config{Namespace: "apps", BuildNamespace: "builds", MaxClients: 3})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); d.Run(ctx) }()
	defer func() { cancel(); <-done }()
	srv := httptest.NewServer(d.Handler())
	defer srv.Close()
	// When failing early, cancel stream contexts before closing the HTTP server.
	defer cancel()
	for !d.hub.ready() {
		select {
		case <-ctx.Done():
			t.Fatal("watch did not sync")
		case <-time.After(20 * time.Millisecond):
		}
	}
	client.ClearActions()
	a := openEvents(t, ctx, srv.URL)
	b := openEvents(t, ctx, srv.URL)
	for _, s := range []*eventReader{a, b} {
		e := s.next(t)
		var initial snapshot
		if e.name != "snapshot" || json.Unmarshal(e.data, &initial) != nil || len(initial.Rows) != 4 || len(initial.Sources) != 4 {
			t.Fatalf("snapshot: %s %s", e.name, e.data)
		}
		if strings.Contains(string(e.data), "private") || strings.Contains(string(e.data), "foreign") || strings.Contains(string(e.data), "NEVER_SEND_RAW_DATA") {
			t.Fatalf("scope leak: %s", e.data)
		}
	}
	if len(client.Actions()) != 0 {
		t.Fatalf("browser caused Kubernetes calls: %+v", client.Actions())
	}
	app = app.DeepCopy()
	app.SetResourceVersion("2")
	if err = unstructured.SetNestedField(app.Object, "Ready", "status", "phase"); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Resource(native.ApplicationGVR).Namespace("apps").UpdateStatus(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*eventReader{a, b} {
		s.await(t, "upsert", func(data []byte) bool {
			return strings.Contains(string(data), `"phase":"Ready"`) && strings.Contains(string(data), `"kind":"applications"`)
		})
	}
	build = build.DeepCopy()
	build.SetResourceVersion("2")
	if err = unstructured.SetNestedField(build.Object, "Succeeded", "status", "phase"); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Resource(nativebuild.BuildGVR).Namespace("builds").UpdateStatus(ctx, build, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*eventReader{a, b} {
		s.await(t, "upsert", func(data []byte) bool { return strings.Contains(string(data), `"phase":"Succeeded"`) })
	}
	if err = client.Resource(native.ReleaseGVR).Namespace("apps").Delete(ctx, "release", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*eventReader{a, b} {
		s.await(t, "delete", func(data []byte) bool { return strings.Contains(string(data), "releases/apps/release") })
	}
	_ = a.response.Body.Close()
	// A reconnect gets the current snapshot, never a stale buffered replay.
	fresh := openEvents(t, ctx, srv.URL)
	e := fresh.next(t)
	var s snapshot
	if e.name != "snapshot" || json.Unmarshal(e.data, &s) != nil || len(s.Rows) != 3 || !strings.Contains(string(e.data), `"phase":"Succeeded"`) {
		t.Fatalf("reconnect: %s", e.data)
	}
}

func TestNativeDashboardHTTPGuards(t *testing.T) {
	d := &Dashboard{hub: newHub(nil, 1)}
	h := d.Handler()
	for _, tc := range []struct {
		method, path, host, origin, site string
		want                             int
	}{
		{"GET", "/", "127.0.0.1:8080", "", "", 200},
		{"GET", "/", "attacker.example", "", "", 403},
		{"GET", "/events", "localhost:8080", "http://attacker.example", "", 403},
		{"GET", "/events", "localhost:8080", "", "cross-site", 403},
		{"POST", "/events", "localhost", "", "", 405},
		{"GET", "/assets/fonts.go", "localhost", "", "", 404},
		{"GET", "/assets/plex-sans-400.woff2", "localhost", "", "", 200},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Host = tc.host
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") || w.Header().Get("Cache-Control") != "no-store" {
			t.Error("missing security headers")
		}
	}
}

func TestNativeDashboardIdleHeartbeat(t *testing.T) {
	h := newHub(nil, 1)
	d := &Dashboard{hub: h}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.stream(w, r, 350*time.Millisecond, 100*time.Millisecond)
	}))
	defer server.Close()
	defer h.close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	s := openEvents(t, ctx, server.URL)
	if e := s.next(t); e.name != "snapshot" {
		t.Fatalf("%+v", e)
	}
	// Heartbeats are spaced farther apart than the per-write timeout.
	for i := 0; i < 2; i++ {
		if e := s.next(t); e.name != "heartbeat" {
			t.Fatalf("%+v", e)
		}
	}
	h.upsert(row{Key: "applications/apps/web", Kind: applications, Namespace: "apps", Name: "web", UID: "uid", Phase: "Ready"})
	s.await(t, "upsert", func(b []byte) bool { return strings.Contains(string(b), "Ready") })
}

func TestNativeDashboardSourceWatchRecovery(t *testing.T) {
	h := newHub([]source{{Kind: applications, Namespace: "apps"}}, 1)
	h.updateSource(applications, boolPtr(true), nil, nil)
	health := &watchHealth{hub: h, kind: applications}
	state := func() string { h.mu.Lock(); defer h.mu.Unlock(); return h.sources[applications].value.State }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := watch.NewRaceFreeFake()
	observed := health.wrap(ctx, first)
	if state() != "Watching" {
		t.Fatal(state())
	}
	first.Stop()
	select {
	case <-observed.ResultChan():
	case <-time.After(time.Second):
		t.Fatal("old watch did not close")
	}
	if state() != "Reconnecting" {
		t.Fatal(state())
	}
	second := watch.NewRaceFreeFake()
	next := health.wrap(ctx, second)
	if state() != "Watching" {
		t.Fatal(state())
	}
	second.Error(&metav1.Status{Status: "Failure", Reason: metav1.StatusReasonExpired, Code: 410})
	select {
	case e := <-next.ResultChan():
		if e.Type != watch.Error {
			t.Fatal(e.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("missing watch error")
	}
	if state() != "Unavailable" {
		t.Fatal(state())
	}
	next.Stop()
	third := watch.NewRaceFreeFake()
	current := health.wrap(ctx, third)
	defer current.Stop()
	if state() != "Watching" {
		t.Fatal(state())
	}
	// A late close from the previous watch must not mark the new one stale.
	select {
	case <-next.ResultChan():
	case <-time.After(time.Second):
		t.Fatal("old watch did not close")
	}
	if state() != "Watching" {
		t.Fatal(state())
	}
}

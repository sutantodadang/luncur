//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

type stagingLoadScope struct {
	Namespace, BuildNamespace, Application, UID string
}

type stagingLoadSource struct {
	Kind, Namespace, State string
}

type stagingLoadRow struct {
	Kind, Namespace, Name, UID, Phase string
}

func (s stagingLoadScope) matches(r stagingLoadRow) bool {
	return r.Kind == "applications" && r.Namespace == s.Namespace && r.Name == s.Application
}

func (s stagingLoadScope) allowed(kind, namespace string) bool {
	switch kind {
	case "applications", "deployments", "releases", "cronjobs", "jobs":
		return namespace == s.Namespace
	case "builds":
		return s.BuildNamespace != "" && namespace == s.BuildNamespace
	default:
		return false
	}
}

func (s stagingLoadScope) verifySnapshot(raw string) error {
	var snap struct {
		Rows    []stagingLoadRow
		Sources []stagingLoadSource
	}
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return errors.New("invalid SSE snapshot")
	}
	required := map[string]bool{"applications": false, "releases": false, "deployments": false}
	if s.BuildNamespace != "" {
		required["builds"] = false
	}
	seen := map[string]bool{}
	for _, src := range snap.Sources {
		if src.State != "Watching" || !s.allowed(src.Kind, src.Namespace) || seen[src.Kind] {
			return errors.New("snapshot has an unhealthy watch source")
		}
		seen[src.Kind] = true
		if _, ok := required[src.Kind]; ok {
			required[src.Kind] = true
		}
	}
	for _, present := range required {
		if !present {
			return errors.New("snapshot missing required watch source")
		}
	}
	found := false
	for _, row := range snap.Rows {
		if !s.allowed(row.Kind, row.Namespace) || !seen[row.Kind] {
			return errors.New("snapshot contains unexpected workload namespace")
		}
		if s.matches(row) {
			if found || row.UID != s.UID || row.Phase != "Ready" {
				return errors.New("sentinel Application identity or readiness differs")
			}
			found = true
		}
	}
	if !found {
		return errors.New("snapshot missing sentinel Application")
	}
	return nil
}

func (s stagingLoadScope) verifyDelta(event, raw string) error {
	switch event {
	case "heartbeat":
		return nil
	case "source":
		var source stagingLoadSource
		if json.Unmarshal([]byte(raw), &source) != nil || source.State != "Watching" ||
			!s.allowed(source.Kind, source.Namespace) {
			return errors.New("watch became unhealthy or left reviewed scope")
		}
	case "upsert":
		var row stagingLoadRow
		if json.Unmarshal([]byte(raw), &row) != nil || !s.allowed(row.Kind, row.Namespace) {
			return errors.New("invalid or out-of-scope delta")
		}
		if s.matches(row) && (row.UID != s.UID || row.Phase != "Ready") {
			return errors.New("sentinel Application changed or became unhealthy")
		}
	case "delete":
		var row struct{ Key, UID string }
		if json.Unmarshal([]byte(raw), &row) != nil || row.UID == "" {
			return errors.New("invalid delete delta")
		}
		key := strings.Split(row.Key, "/")
		if len(key) != 3 || !s.allowed(key[0], key[1]) {
			return errors.New("out-of-scope delete delta")
		}
		if key[0] == "applications" && key[2] == s.Application {
			return errors.New("sentinel Application deleted")
		}
	case "access-lost":
		return errors.New("authorization lost during load probe")
	default:
		return errors.New("unexpected SSE event")
	}
	return nil
}

// Luncur emits single-line JSON SSE frames with event/data fields. Bound
// buffers explicitly and reject malformed frames; never log payloads, tokens,
// or actual resource names from responses.
func stagingFrame(scanner *bufio.Scanner) (event, data string, err error) {
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if event != "" && data != "" {
				return event, data, nil
			}
			if event != "" || data != "" {
				return "", "", errors.New("incomplete SSE frame")
			}
		case strings.HasPrefix(line, "event: "):
			if event != "" {
				return "", "", errors.New("duplicate SSE event")
			}
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			if data != "" {
				return "", "", errors.New("duplicate SSE data")
			}
			data = strings.TrimPrefix(line, "data: ")
		case strings.HasPrefix(line, ":"):
			// SSE comment; it is not a verified application heartbeat.
		default:
			return "", "", errors.New("unexpected SSE field")
		}
	}
	if err := scanner.Err(); err != nil {
		return "", "", err
	}
	return "", "", io.EOF
}

func stagingLoadURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", errors.New("explicit HTTPS dashboard origin without credentials, query or path required")
	}
	u.Path = "/events"
	return u.String(), nil
}

func stagingLoadTokens(path string, clients int) ([]string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<20 {
		return nil, errors.New("token file must be a private regular file (0600, max 1 MiB)")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open reviewed token file")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || opened.Mode().Perm()&0077 != 0 || !os.SameFile(info, opened) {
		return nil, errors.New("token file identity or permissions changed")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return nil, errors.New("cannot read bounded token file")
	}
	tokens := strings.Fields(string(raw))
	if len(tokens) != 1 && len(tokens) != clients {
		return nil, errors.New("supply one token or exactly one token per client")
	}
	for _, token := range tokens {
		if len(token) > 16<<10 || strings.ContainsAny(token, "\r\n\x00") {
			return nil, errors.New("invalid token file format")
		}
	}
	return tokens, nil
}

type stagingLoadResult struct {
	Snapshot   time.Duration
	Heartbeats int
	Err        error
}

// Read-only probe of one genuine dashboard stream through the operator's
// staging HTTPS gateway. A healthy run must receive a complete, authorized,
// current snapshot and real heartbeat frames until the shared hold finishes.
func stagingLoadStream(ctx context.Context, client *http.Client, endpoint, token string, scope stagingLoadScope, ready chan<- stagingLoadResult) (result stagingLoadResult) {
	defer func() {
		if result.Snapshot == 0 {
			ready <- result
		}
	}()
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := time.AfterFunc(35*time.Second, cancel)
	defer idle.Stop()
	start := time.Now()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		result.Err = errors.New("cannot construct SSE request")
		return result
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		result.Err = errors.New("SSE request failed")
		return result
	}
	defer resp.Body.Close()
	contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || contentType != "text/event-stream" {
		result.Err = fmt.Errorf("expected SSE HTTP 200, received HTTP %d", resp.StatusCode)
		return result
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	event, raw, err := stagingFrame(scanner)
	if err != nil || event != "snapshot" {
		result.Err = errors.New("missing initial SSE snapshot")
		return result
	}
	if err := scope.verifySnapshot(raw); err != nil {
		result.Err = err
		return result
	}
	result.Snapshot = time.Since(start)
	ready <- result
	idle.Reset(40 * time.Second)
	for {
		event, raw, err = stagingFrame(scanner)
		if err != nil {
			// A deliberate global cancellation at the end of the hold is
			// success, but per-stream timeout or early closure is not.
			if ctx.Err() == nil {
				result.Err = errors.New("stream disconnected or stalled before hold ended")
			}
			return result
		}
		if err = scope.verifyDelta(event, raw); err != nil {
			result.Err = err
			return result
		}
		if event == "heartbeat" {
			result.Heartbeats++
		}
		idle.Reset(40 * time.Second)
	}
}

func TestNativeDashboardStagingLoad(t *testing.T) {
	if os.Getenv("LUNCUR_STAGING_LOAD_E2E") != "1" {
		t.Skip("explicit authorized staging load probe not enabled")
	}
	endpoint, err := stagingLoadURL(os.Getenv("LUNCUR_LOAD_ORIGIN"))
	if err != nil {
		t.Fatal(err)
	}
	scope := stagingLoadScope{Namespace: os.Getenv("LUNCUR_LOAD_NAMESPACE"), BuildNamespace: os.Getenv("LUNCUR_LOAD_BUILD_NAMESPACE"), Application: os.Getenv("LUNCUR_LOAD_APPLICATION"), UID: os.Getenv("LUNCUR_LOAD_APP_UID")}
	if !strings.HasPrefix(scope.Namespace, "luncur-load-") || len(validation.IsDNS1123Label(scope.Namespace)) != 0 ||
		len(validation.IsDNS1123Label(scope.Application)) != 0 || scope.UID == "" ||
		(scope.BuildNamespace != "" && (!strings.HasPrefix(scope.BuildNamespace, "luncur-load-") || len(validation.IsDNS1123Label(scope.BuildNamespace)) != 0)) {
		t.Fatal("reviewed sentinel UID/name in dedicated luncur-load-* staging namespace required")
	}
	integer := func(name string, fallback, low, high int) int {
		t.Helper()
		if os.Getenv(name) == "" {
			return fallback
		}
		n, err := strconv.Atoi(os.Getenv(name))
		if err != nil || n < low || n > high {
			t.Fatalf("%s must be between %d and %d", name, low, high)
		}
		return n
	}
	clients := integer("LUNCUR_LOAD_CLIENTS", 64, 1, 1024)
	hold := time.Duration(integer("LUNCUR_LOAD_HOLD_SECONDS", 90, 60, 600)) * time.Second
	ramp := time.Duration(integer("LUNCUR_LOAD_RAMP_SECONDS", 10, 1, 60)) * time.Second
	slo := time.Duration(integer("LUNCUR_LOAD_P99_MS", 3000, 1, 30000)) * time.Millisecond
	tokens, err := stagingLoadTokens(os.Getenv("LUNCUR_LOAD_TOKEN_FILE"), clients)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true,
		MaxConnsPerHost: clients, ResponseHeaderTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	ready, done := make(chan stagingLoadResult, clients), make(chan stagingLoadResult, clients)
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			timer := time.NewTimer(ramp * time.Duration(i) / time.Duration(clients))
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return
			}
			done <- stagingLoadStream(ctx, client, endpoint, tokens[i%len(tokens)], scope, ready)
		}(i)
	}
	latencies := make([]time.Duration, 0, clients)
	deadline := time.NewTimer(ramp + 35*time.Second)
	defer deadline.Stop()
	for range clients {
		select {
		case r := <-ready:
			if r.Err != nil {
				t.Fatal(r.Err)
			}
			latencies = append(latencies, r.Snapshot)
		case <-deadline.C:
			t.Fatalf("only %d/%d verified initial snapshots before deadline", len(latencies), clients)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	percentile := func(n int) time.Duration { return latencies[(clients*n+99)/100-1] }
	t.Logf("staging SSE clients=%d snapshot p50=%s p95=%s p99=%s max=%s", clients, percentile(50), percentile(95), percentile(99), latencies[clients-1])
	if percentile(99) > slo {
		t.Fatalf("snapshot p99 exceeded explicit budget %s", slo)
	}
	t.Logf("all clients active; holding %s (at least two heartbeat frames per connection)", hold)
	timer := time.NewTimer(hold)
	defer timer.Stop()
	select {
	case r := <-done:
		t.Fatalf("stream ended before hold completed: %v", r.Err)
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	minHeartbeats := int(^uint(0) >> 1)
	for range clients {
		r := <-done
		if r.Err != nil || r.Heartbeats < 2 {
			t.Fatalf("stream failed or lacked heartbeats: %v", r.Err)
		}
		minHeartbeats = min(minHeartbeats, r.Heartbeats)
	}
	t.Logf("staging SSE verified %d/%d uninterrupted streams, min heartbeats=%d", clients, clients, minHeartbeats)
}

func TestStagingLoadProtocol(t *testing.T) {
	scope := stagingLoadScope{Namespace: "luncur-load-test", Application: "sentinel", UID: "app-uid"}
	raw := `{"sources":[{"kind":"applications","namespace":"luncur-load-test","state":"Watching"},{"kind":"deployments","namespace":"luncur-load-test","state":"Watching"},{"kind":"releases","namespace":"luncur-load-test","state":"Watching"}],"rows":[{"kind":"applications","namespace":"luncur-load-test","name":"sentinel","uid":"app-uid","phase":"Ready"}]}`
	if err := scope.verifySnapshot(raw); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(raw, "app-uid", "wrong", 1), strings.Replace(raw, "Watching", "Unavailable", 1), strings.ReplaceAll(raw, "luncur-load-test", "other-team"), strings.Replace(raw, "Ready", "Progressing", 1), "{}"} {
		if scope.verifySnapshot(bad) == nil {
			t.Fatal("unsafe snapshot accepted")
		}
	}
	if scope.verifyDelta("access-lost", "{}") == nil || scope.verifyDelta("source", `{"kind":"applications","namespace":"luncur-load-test","state":"Unavailable"}`) == nil {
		t.Fatal("revocation or stale source accepted")
	}
	if scope.verifyDelta("delete", `{"key":"applications/luncur-load-test/sentinel","uid":"app-uid"}`) == nil ||
		scope.verifyDelta("delete", `{"key":"applications/other-team/app","uid":"other"}`) == nil ||
		scope.verifyDelta("delete", `{"key":"deployments/luncur-load-test/other","uid":"other"}`) != nil {
		t.Fatal("delete scope validation incorrect")
	}
	scanner := bufio.NewScanner(strings.NewReader("event: snapshot\ndata: " + raw + "\n\nevent: heartbeat\ndata: {}\n\n"))
	if event, payload, err := stagingFrame(scanner); err != nil || event != "snapshot" || payload != raw {
		t.Fatal("valid snapshot frame rejected")
	}
	if event, _, err := stagingFrame(scanner); err != nil || event != "heartbeat" {
		t.Fatal("valid heartbeat rejected")
	}
	if _, _, err := stagingFrame(bufio.NewScanner(strings.NewReader("event: snapshot\n\n"))); err == nil {
		t.Fatal("incomplete frame accepted")
	}
	for _, origin := range []string{"http://staging.example.com", "https://user@staging.example.com", "https://staging.example.com/path", "https://staging.example.com/?token=bad"} {
		if _, err := stagingLoadURL(origin); err == nil {
			t.Fatal("unsafe origin accepted")
		}
	}
}

// Exercise the actual HTTP reader, not only isolated frame parsing. The
// test server uses a synthetic token and a TLS certificate trusted by the
// fixture client; the staging transport never disables TLS verification.
func TestStagingLoadStreamRevocation(t *testing.T) {
	scope := stagingLoadScope{Namespace: "luncur-load-test", Application: "sentinel", UID: "app-uid"}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/events" ||
			r.Header.Get("Authorization") != "Bearer fixture-token" || r.Header.Get("Accept") != "text/event-stream" {
			http.Error(w, "incorrect probe request", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: snapshot\ndata: "+`{"sources":[{"kind":"applications","namespace":"luncur-load-test","state":"Watching"},{"kind":"deployments","namespace":"luncur-load-test","state":"Watching"},{"kind":"releases","namespace":"luncur-load-test","state":"Watching"}],"rows":[{"kind":"applications","namespace":"luncur-load-test","name":"sentinel","uid":"app-uid","phase":"Ready"}]}`+"\n\n")
		_, _ = fmt.Fprint(w, "event: heartbeat\ndata: {}\n\nevent: access-lost\ndata: {}\n\n")
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready := make(chan stagingLoadResult, 1)
	result := stagingLoadStream(ctx, server.Client(), server.URL+"/events", "fixture-token", scope, ready)
	initial := <-ready
	if initial.Err != nil || initial.Snapshot == 0 || result.Heartbeats != 1 ||
		result.Err == nil || result.Err.Error() != "authorization lost during load probe" {
		t.Fatalf("unexpected stream result: initial=%+v final=%+v", initial, result)
	}
}

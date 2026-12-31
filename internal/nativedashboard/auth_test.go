package nativedashboard

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authnv1 "k8s.io/api/authentication/v1"
	authzv1 "k8s.io/api/authorization/v1"
	"k8s.io/client-go/rest"
)

const testOrigin = "https://dashboard.example.com"

func testConfig(s *httptest.Server) *rest.Config {
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	return &rest.Config{
		Host: s.URL, TLSClientConfig: rest.TLSClientConfig{CAData: ca},
		BearerToken: "reader-service-account", Username: "reader", Password: "password",
		Impersonate: rest.ImpersonationConfig{UserName: "reader"},
	}
}

func testTeamDashboard() *Dashboard {
	scope := resources(Config{Namespace: "apps", BuildNamespace: "builds", MaxClients: 4})
	var sources []source
	for _, r := range scope {
		sources = append(sources, r.source)
	}
	d := &Dashboard{hub: newHub(sources, 4), scope: scope}
	d.hub.upsert(row{Key: "applications/apps/private", Kind: applications, Namespace: "apps", Name: "private", UID: "uid", Phase: "Ready"})
	return d
}

func teamRequest(path, token string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, testOrigin+path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func TestNativeDashboardTeamScope(t *testing.T) {
	var reviews atomic.Int32
	requests := make(chan authzv1.ResourceAttributes, 16)
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") == "Bearer reader-service-account" ||
			r.Header.Get("Impersonate-User") != "" {
			t.Error("review used wrong credentials or method")
		}
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/authentication.k8s.io/v1/selfsubjectreviews":
			if token == "expired" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			identity := authnv1.UserInfo{Username: "oidc:alice", Groups: []string{"system:authenticated"}}
			if token == "anonymous" {
				identity = authnv1.UserInfo{Username: "system:anonymous", Groups: []string{"system:unauthenticated"}}
			}
			_ = json.NewEncoder(w).Encode(authnv1.SelfSubjectReview{Status: authnv1.SelfSubjectReviewStatus{UserInfo: identity}})
		case "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
			var review authzv1.SelfSubjectAccessReview
			if err := json.NewDecoder(r.Body).Decode(&review); err != nil || review.Spec.ResourceAttributes == nil {
				t.Error("invalid review request")
				w.WriteHeader(400)
				return
			}
			a := *review.Spec.ResourceAttributes
			reviews.Add(1)
			if token == "allowed" {
				requests <- a
			}
			review.Status.Allowed = token != "denied" || a.Resource != "builds" || a.Verb != "watch"
			if token == "uncertain" {
				review.Status.EvaluationError = "internal details must not leak"
			}
			_ = json.NewEncoder(w).Encode(review)
		default:
			t.Errorf("unexpected review path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	d := testTeamDashboard()
	defer d.hub.close()
	handler, err := d.TeamHandler(testOrigin, testConfig(api))
	if err != nil {
		t.Fatal(err)
	}

	// A successful review requires all eight exact namespace-scoped checks.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, teamRequest("/", "allowed"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `data-team-mode="true"`) || reviews.Load() != 8 {
		t.Fatalf("expected team UI after 8 checks: %d, %d", w.Code, reviews.Load())
	}
	for _, r := range d.scope {
		for _, verb := range []string{"list", "watch"} {
			want := authzv1.ResourceAttributes{Namespace: r.source.Namespace, Group: r.gvr.Group, Version: r.gvr.Version, Resource: r.gvr.Resource, Verb: verb}
			got := <-requests
			if got.Namespace != want.Namespace || got.Group != want.Group || got.Version != want.Version || got.Resource != want.Resource || got.Verb != want.Verb ||
				got.Name != "" || got.Subresource != "" || got.FieldSelector != nil || got.LabelSelector != nil {
				t.Fatalf("review scope %+v, want %+v", got, want)
			}
		}
	}
	for _, tc := range []struct {
		name, token string
		code        int
		modify      func(*http.Request)
	}{
		{name: "missing", code: 401},
		{name: "spoofed identity", code: 401, modify: func(r *http.Request) {
			r.Header.Set("X-Forwarded-User", "admin")
			r.Header.Set("X-Forwarded-Groups", "system:masters")
		}},
		{name: "expired", token: "expired", code: 401},
		{name: "anonymous", token: "anonymous", code: 401},
		{name: "missing one build permission", token: "denied", code: 403},
		{name: "evaluation failure", token: "uncertain", code: 503},
		{name: "duplicate credential", token: "allowed", code: 401, modify: func(r *http.Request) { r.Header.Add("Authorization", "Bearer other") }},
		{name: "malformed", token: "bad token", code: 401},
		{name: "host spoof", token: "allowed", code: 403, modify: func(r *http.Request) { r.Host = "evil.test"; r.Header.Set("X-Forwarded-Host", "dashboard.example.com") }},
		{name: "plaintext", token: "allowed", code: 403, modify: func(r *http.Request) { r.TLS = nil; r.Header.Set("X-Forwarded-Proto", "https") }},
		{name: "cross-origin", token: "allowed", code: 403, modify: func(r *http.Request) { r.Header.Set("Origin", "https://evil.test") }},
		{name: "cross-site event", token: "allowed", code: 403, modify: func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			r.Header.Set("Sec-Fetch-Mode", "navigate")
			r.Header.Set("Sec-Fetch-Dest", "document")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := teamRequest("/events", tc.token)
			if tc.modify != nil {
				tc.modify(r)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.code || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "internal details") ||
				strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
				t.Fatalf("status %d, body %q", w.Code, w.Body.String())
			}
		})
	}
	// Top-level navigation after an IdP redirect is allowed, not SSE.
	r := teamRequest("/", "allowed")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-Dest", "document")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("SSO navigation returned %d", w.Code)
	}
}

func TestNativeDashboardTeamReviewTransport(t *testing.T) {
	var redirected atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { redirected.Store(true); w.WriteHeader(200) }))
	defer target.Close()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer api.Close()
	scope := resources(Config{Namespace: "apps"})
	cfg := testConfig(api)
	access, err := newTeamAccess(cfg, scope)
	if err != nil {
		t.Fatal(err)
	}
	if status := access.authorize(context.Background(), "caller"); status != 503 || redirected.Load() {
		t.Fatalf("redirect followed or accepted: %d", status)
	}
	cfg.Insecure = true
	if _, err := newTeamAccess(cfg, scope); err == nil {
		t.Fatal("accepted insecure API transport")
	}
	cfg.Insecure = false
	cfg.Host = target.URL
	if _, err := newTeamAccess(cfg, scope); err == nil {
		t.Fatal("accepted plaintext API transport")
	}
}

func TestNativeDashboardTeamRevocation(t *testing.T) {
	d := testTeamDashboard()
	defer d.hub.close()
	var checks atomic.Int32
	var revoked atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.streamAuthorized(w, r, 10*time.Millisecond, time.Second, 40*time.Millisecond, func(context.Context) int {
			checks.Add(1)
			if revoked.Load() {
				return http.StatusForbidden
			}
			return http.StatusOK
		})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	scanner := bufio.NewScanner(resp.Body)
	var sawSnapshot, sawAccessLost bool
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, `"name":"private"`) {
			sawSnapshot = true
			revoked.Store(true)
		}
		if line == "event: access-lost" {
			sawAccessLost = true
		}
		if sawAccessLost && strings.Contains(line, `"name":`) {
			t.Fatal("resource data after access lost")
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !sawSnapshot || !sawAccessLost || checks.Load() < 1 {
		t.Fatalf("snapshot=%v access-lost=%v checks=%d", sawSnapshot, sawAccessLost, checks.Load())
	}
}

func TestNativeDashboardTeamOrigin(t *testing.T) {
	for _, value := range []string{"http://example.com", "https://", "https://example.com/path", "https://user@example.com", "https://example.com?q=1", "https://example.com#fragment", "https://example.com:443", "https://example.com:99999", "https://example.com:00080", "https://bad_host.example.com"} {
		if _, err := TeamOrigin(value); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
	if u, err := TeamOrigin(testOrigin + "/"); err != nil || u.String() != testOrigin {
		t.Fatalf("canonicalization: %v %v", u, err)
	}
}

func TestNativeDashboardConcurrentReviewCoalescing(t *testing.T) {
	var identities, permissions atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	var revoked atomic.Bool
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/authentication.k8s.io/v1/selfsubjectreviews":
			n := identities.Add(1)
			if n == 1 {
				close(entered)
				<-release
			}
			if r.Header.Get("Authorization") == "Bearer other" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(authnv1.SelfSubjectReview{Status: authnv1.SelfSubjectReviewStatus{UserInfo: authnv1.UserInfo{Username: "oidc:alice", Groups: []string{"system:authenticated"}}}})
		case "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
			permissions.Add(1)
			_ = json.NewEncoder(w).Encode(authzv1.SelfSubjectAccessReview{Status: authzv1.SubjectAccessReviewStatus{Allowed: !revoked.Load()}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()
	var once sync.Once
	defer once.Do(func() { close(release) })
	access, err := newTeamAccess(testConfig(api), resources(Config{Namespace: "apps"}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const clients = 50
	results := make(chan int, clients)
	go func() { results <- access.authorize(ctx, "same-token") }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for range clients - 1 {
		go func() { results <- access.authorize(ctx, "same-token") }()
	}
	// Wait for all followers to join the still-running review.
	for {
		access.mu.Lock()
		flight := access.inflight[sha256.Sum256([]byte("same-token"))]
		joined := flight != nil && flight.waiters == clients-1
		access.mu.Unlock()
		if joined {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("followers did not join")
		case <-time.After(time.Millisecond):
		}
	}
	// Another credential must not share a successful authorization even
	// when it arrives while the first review is in flight.
	if status := access.authorize(ctx, "other"); status != http.StatusUnauthorized {
		t.Fatalf("different token shared credentials: %d", status)
	}
	once.Do(func() { close(release) })
	for range clients {
		select {
		case status := <-results:
			if status != http.StatusOK {
				t.Fatalf("valid joined request status %d", status)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if identities.Load() != 2 || permissions.Load() != int32(len(access.scope)*2) {
		t.Fatalf("unexpected API reviews: identity=%d permission=%d", identities.Load(), permissions.Load())
	}
	access.mu.Lock()
	n := len(access.inflight)
	access.mu.Unlock()
	if n != 0 {
		t.Fatal("completed review retained")
	}
	// There is no success TTL/cache: the very next request sees revocation.
	revoked.Store(true)
	if status := access.authorize(ctx, "same-token"); status != http.StatusForbidden || identities.Load() != 3 {
		t.Fatalf("revocation not rechecked: %d, identities=%d", status, identities.Load())
	}
}

func TestNativeDashboardRenewalJitterDoesNotExtendLease(t *testing.T) {
	seen := map[time.Duration]bool{}
	for range 100 {
		delay := renewalDelay(accessLease)
		if delay > accessLease || delay < accessLease-accessLease/6 {
			t.Fatalf("invalid auth lease jitter %s", delay)
		}
		seen[delay] = true
	}
	if len(seen) < 2 {
		t.Fatal("renewal interval not jittered")
	}
}

func TestNativeDashboardReviewFollowerBoundAndCancellation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusForbidden)
	}))
	defer api.Close()
	var once sync.Once
	defer once.Do(func() { close(release) })
	a, err := newTeamAccess(testConfig(api), resources(Config{Namespace: "apps"}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results := make(chan int, maxReviewWaiters+1)
	go func() { results <- a.authorize(ctx, "token") }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	follower, stopFollower := context.WithCancel(ctx)
	defer stopFollower()
	go func() { results <- a.authorize(follower, "token") }()
	for range maxReviewWaiters - 1 {
		go func() { results <- a.authorize(ctx, "token") }()
	}
	waiters := func(want int) {
		t.Helper()
		for {
			a.mu.Lock()
			flight := a.inflight[sha256.Sum256([]byte("token"))]
			ready := flight != nil && flight.waiters == want
			a.mu.Unlock()
			if ready {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("expected %d waiters", want)
			case <-time.After(time.Millisecond):
			}
		}
	}
	waiters(maxReviewWaiters)
	if status := a.authorize(ctx, "token"); status != http.StatusServiceUnavailable {
		t.Fatalf("review waiter limit bypassed: %d", status)
	}
	stopFollower()
	select {
	case status := <-results:
		if status != http.StatusServiceUnavailable {
			t.Fatalf("canceled follower authorized: %d", status)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waiters(maxReviewWaiters - 1)
	once.Do(func() { close(release) })
	for range maxReviewWaiters {
		select {
		case status := <-results:
			if status != http.StatusForbidden {
				t.Fatalf("failed leader review granted access: %d", status)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

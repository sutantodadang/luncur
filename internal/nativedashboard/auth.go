package nativedashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	authnv1 "k8s.io/api/authentication/v1"
	authzv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
)

const (
	reviewTimeout    = 8 * time.Second
	accessLease      = 30 * time.Second
	maxTokenBytes    = 16 << 10
	maxReviewWaiters = 64
)

// TeamOrigin validates the single, externally visible HTTPS origin. The team
// listener requires TLS; forwarded host/proto and identity headers are ignored.
func TeamOrigin(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" ||
		u.Host != strings.ToLower(u.Host) || strings.HasSuffix(u.Host, ":") || u.Port() == "443" {
		return nil, fmt.Errorf("team URL must be a canonical HTTPS origin (no path, query, credentials or explicit default port)")
	}
	if net.ParseIP(u.Hostname()) == nil && len(validation.IsDNS1123Subdomain(u.Hostname())) != 0 {
		return nil, fmt.Errorf("team URL must contain a valid DNS name or IP address")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return nil, fmt.Errorf("team URL must contain a canonical TCP port")
		}
	}
	u.Path = ""
	return u, nil
}

// teamAccess is deliberately separate from the informer client. Every review
// is authenticated by the caller's bearer token, not by the reader SA, and
// no API-server impersonation, local JWT parsing or user/group headers are used.
type teamAccess struct {
	server   *url.URL
	client   *http.Client
	scope    []resource
	slots    chan struct{}
	mu       sync.Mutex
	inflight map[[sha256.Size]byte]*reviewFlight
}

// There is no completed-result cache. Only requests that overlap a live
// review of the same exact token and fixed scope share that review.
type reviewFlight struct {
	done    chan struct{}
	status  int
	waiters int
}

func newTeamAccess(cfg *rest.Config, scope []resource) (*teamAccess, error) {
	if cfg == nil || len(scope) == 0 {
		return nil, fmt.Errorf("team mode requires a Kubernetes API and watch scope")
	}
	u, err := url.Parse(cfg.Host)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || cfg.Insecure {
		return nil, fmt.Errorf("team mode requires a verified HTTPS Kubernetes API")
	}
	// AnonymousClientConfig strips bearer files, client certificates, exec/auth
	// providers, impersonation and arbitrary transport wrappers. Only the
	// trusted API endpoint/CA and network settings are retained.
	transport, err := rest.TransportFor(rest.AnonymousClientConfig(cfg))
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes review transport: %w", err)
	}
	return &teamAccess{
		server: u, scope: scope, slots: make(chan struct{}, 16), inflight: make(map[[sha256.Size]byte]*reviewFlight),
		client: &http.Client{Transport: transport, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			// Do not send bearer credentials to a redirected endpoint.
			return http.ErrUseLastResponse
		}},
	}, nil
}

func bearer(r *http.Request) string {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return ""
	}
	scheme, token, found := strings.Cut(values[0], " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || token == "" || len(token) > maxTokenBytes {
		return ""
	}
	for _, c := range token {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~+/=", c)) {
			return ""
		}
	}
	return token
}

// review requests are small, fixed POSTs; never return API response details,
// tokens or identity claims to the browser or logs.
func (a *teamAccess) review(ctx context.Context, token, path string, request, result any) int {
	payload, err := json.Marshal(request)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.server.JoinPath(path).String(), bytes.NewReader(payload))
	if err != nil {
		return http.StatusServiceUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	response, err := a.client.Do(req)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return response.StatusCode
	case http.StatusOK, http.StatusCreated:
		if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(result); err == nil {
			return http.StatusOK
		}
	}
	return http.StatusServiceUnavailable
}

// authorize grants access only to users with unconditional list AND watch on
// every source in the snapshot. No partial or resource-name-only permission
// can accidentally expose a shared namespace cache.
func (a *teamAccess) authorize(ctx context.Context, token string) int {
	if token == "" {
		return http.StatusUnauthorized
	}
	if ctx.Err() != nil {
		return http.StatusServiceUnavailable
	}
	key := sha256.Sum256([]byte(token))
	a.mu.Lock()
	if flight := a.inflight[key]; flight != nil {
		if flight.waiters >= maxReviewWaiters {
			a.mu.Unlock()
			return http.StatusServiceUnavailable
		}
		flight.waiters++
		a.mu.Unlock()
		defer func() {
			a.mu.Lock()
			flight.waiters--
			a.mu.Unlock()
		}()
		select {
		case <-ctx.Done():
			return http.StatusServiceUnavailable
		case <-flight.done:
			if ctx.Err() != nil {
				return http.StatusServiceUnavailable
			}
			return flight.status
		}
	}
	select {
	case a.slots <- struct{}{}:
	default:
		a.mu.Unlock()
		return http.StatusServiceUnavailable
	}
	flight := &reviewFlight{done: make(chan struct{})}
	a.inflight[key] = flight
	a.mu.Unlock()

	// If the initiating request is canceled, every joined request fails
	// closed. A subsequent request makes a fresh Kubernetes review.
	status := a.authorizeFresh(ctx, token)
	if ctx.Err() != nil {
		status = http.StatusServiceUnavailable
	}
	a.mu.Lock()
	flight.status = status
	delete(a.inflight, key)
	<-a.slots
	close(flight.done)
	a.mu.Unlock()
	return status
}

func (a *teamAccess) authorizeFresh(ctx context.Context, token string) int {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	var identity authnv1.SelfSubjectReview
	if status := a.review(ctx, token, "/apis/authentication.k8s.io/v1/selfsubjectreviews",
		&authnv1.SelfSubjectReview{TypeMeta: metav1.TypeMeta{APIVersion: "authentication.k8s.io/v1", Kind: "SelfSubjectReview"}}, &identity); status != http.StatusOK {
		return status
	}
	user := identity.Status.UserInfo
	if user.Username == "" || user.Username == "system:anonymous" || !slices.Contains(user.Groups, "system:authenticated") || slices.Contains(user.Groups, "system:unauthenticated") {
		return http.StatusUnauthorized
	}
	for _, r := range a.scope {
		for _, verb := range []string{"list", "watch"} {
			request := authzv1.SelfSubjectAccessReview{
				TypeMeta: metav1.TypeMeta{APIVersion: "authorization.k8s.io/v1", Kind: "SelfSubjectAccessReview"},
				Spec: authzv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authzv1.ResourceAttributes{
					Namespace: r.source.Namespace, Group: r.gvr.Group, Version: r.gvr.Version, Resource: r.gvr.Resource, Verb: verb,
				}},
			}
			var result authzv1.SelfSubjectAccessReview
			if status := a.review(ctx, token, "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", &request, &result); status != http.StatusOK {
				return status
			}
			if result.Status.EvaluationError != "" {
				return http.StatusServiceUnavailable
			}
			if !result.Status.Allowed || result.Status.Denied {
				return http.StatusForbidden
			}
		}
	}
	return http.StatusOK
}

func denyAccess(w http.ResponseWriter, status int) {
	switch status {
	case http.StatusUnauthorized:
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "Sign in through the configured identity gateway. Kubernetes authentication is required.", status)
	case http.StatusForbidden:
		http.Error(w, "Kubernetes denies list/watch access to this dashboard scope. Contact your team administrator.", status)
	default:
		w.Header().Set("Retry-After", "3")
		http.Error(w, "Kubernetes authorization unavailable. Retry shortly.", http.StatusServiceUnavailable)
	}
}

package services

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/forward/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeForwardRepo struct {
	repositories.Repository
	setting string
	project store.Project
	app     store.App
	env     store.Environment
	projErr error
}

func (f *fakeForwardRepo) GetSetting(context.Context, string) (string, error) {
	if f.setting == "" {
		return "", errors.New("unset")
	}
	return f.setting, nil
}
func (f *fakeForwardRepo) GetProject(context.Context, string) (store.Project, error) {
	if f.projErr != nil {
		return store.Project{}, f.projErr
	}
	return f.project, nil
}
func (f *fakeForwardRepo) GetApp(context.Context, int64, string) (store.App, error) {
	return f.app, nil
}
func (f *fakeForwardRepo) GetEnvironmentByID(context.Context, int64) (store.Environment, error) {
	return f.env, nil
}
func (f *fakeForwardRepo) GetProjectByID(context.Context, int64) (store.Project, error) {
	if f.projErr != nil {
		return store.Project{}, f.projErr
	}
	return f.project, nil
}

func TestTokenAndServiceRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_700_000_000, 0)
	tok := MintToken(key, 42, now.Add(60*time.Second))
	id, ok := VerifyToken(key, tok, now)
	if !ok || id != 42 {
		t.Fatalf("want (42,true), got (%d,%v)", id, ok)
	}
	if _, ok := VerifyToken(key, tok, now.Add(61*time.Second)); ok {
		t.Fatal("expired token verified")
	}
	bad := strings.Replace(tok, "42.", "43.", 1)
	if _, ok := VerifyToken(key, bad, now); ok {
		t.Fatal("tampered token verified")
	}
	for _, g := range []string{"", "x", "1.2", "1.2.zz", "a.b.cc"} {
		if _, ok := VerifyToken(key, g, now); ok {
			t.Fatalf("garbage %q verified", g)
		}
	}

	svc := NewService(Dependencies{
		Repository: &fakeForwardRepo{},
		Key:        func() []byte { return key },
		Now:        func() time.Time { return now },
	})
	handoff := svc.MintHandoffToken(7)
	if got, ok := svc.VerifyToken(handoff); !ok || got != 7 {
		t.Fatalf("handoff token = (%d,%v)", got, ok)
	}
}

func TestHostResolutionAndNamespace(t *testing.T) {
	repo := &fakeForwardRepo{
		project: store.Project{ID: 1, Name: "waku", Namespace: "luncur-waku"},
		app:     store.App{ID: 2, Name: "api", ProjectID: 1, Port: 8001},
	}
	var publishedHost string
	svc := NewService(Dependencies{
		Repository: repo,
		ExternalIP: func() string { return "1.2.3.4" },
		PublishRoute: func(_ context.Context, host string, _ store.App) error {
			publishedHost = host
			return nil
		},
	})
	if got := svc.ForwardHost(context.Background(), repo.project, repo.app); got != "api--waku.1.2.3.4.sslip.io" {
		t.Fatalf("host = %q", got)
	}
	p, a, ok := svc.ResolveForwardHost(context.Background(), "api--waku.1.2.3.4.sslip.io:443")
	if !ok || p.ID != 1 || a.ID != 2 {
		t.Fatalf("resolve = %+v %+v %v", p, a, ok)
	}
	if _, _, ok := svc.ResolveForwardHost(context.Background(), "x.y.api--waku.1.2.3.4.sslip.io"); ok {
		t.Fatal("nested label resolved")
	}

	repo.setting = "example.com"
	if _, _, ok := svc.ResolveForwardHost(context.Background(), "api--waku.1.2.3.4.sslip.io"); ok {
		t.Fatal("stale sslip.io host resolved with panel_domain")
	}
	if _, err := svc.PublishRoute(context.Background(), repo.project, repo.app); err != nil {
		t.Fatalf("publish route failed: %v", err)
	}
	if publishedHost != "api--waku.example.com" {
		t.Fatalf("published host = %q", publishedHost)
	}

	if ns, err := svc.AppNamespace(context.Background(), repo.app); err != nil || ns != "luncur-waku" {
		t.Fatalf("namespace = %q err=%v", ns, err)
	}
	repo.app.EnvironmentID = 9
	repo.env = store.Environment{Namespace: "luncur-waku-dev"}
	if ns, err := svc.AppNamespace(context.Background(), repo.app); err != nil || ns != "luncur-waku-dev" {
		t.Fatalf("env namespace = %q err=%v", ns, err)
	}

	u := ProxyTarget(store.Project{Namespace: "luncur-waku"}, store.App{Name: "api", Port: 8001})
	if u.String() != "http://api.luncur-waku:80" {
		t.Fatalf("target = %s", u)
	}
	if got := svc.TunnelAddress(store.App{Name: "api"}, store.Environment{Namespace: "ns"}); got != "api.ns:80" {
		t.Fatalf("tunnel addr = %q", got)
	}
}

func TestHooksAndPolicy(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_700_000_000, 0)
	dialed := ""
	allowed := false
	target := &url.URL{Scheme: "http", Host: "backend:80"}
	svc := NewService(Dependencies{
		Repository: &fakeForwardRepo{},
		Key:        func() []byte { return key },
		Now:        func() time.Time { return now },
		Dial: func(_ context.Context, network, addr string) (net.Conn, error) {
			dialed = network + " " + addr
			return nil, errors.New("dial")
		},
		ProxyTargetFn:  func(store.Project, store.App) *url.URL { return target },
		RateLimitAllow: func(string) bool { return allowed },
		PublishRoute: func(context.Context, string, store.App) error {
			return errors.New("publish failed")
		},
	})
	if _, err := svc.Dial(context.Background(), "api.ns:80"); err == nil || dialed != "tcp api.ns:80" {
		t.Fatalf("dial err=%v dialed=%q", err, dialed)
	}
	if svc.Allow("1.2.3.4") {
		t.Fatal("rate limit allowed")
	}
	allowed = true
	if !svc.Allow("1.2.3.4") {
		t.Fatal("rate limit rejected")
	}
	if got := svc.ProxyTarget(store.Project{}, store.App{}); got != target {
		t.Fatalf("override target = %v", got)
	}
	if _, err := svc.PublishRoute(context.Background(), store.Project{}, store.App{}); err == nil {
		t.Fatal("publish error swallowed")
	}
}

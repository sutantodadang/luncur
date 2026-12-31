// Package services contains forward token, host resolution, tunnel and proxy policy.
package services

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/forward/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

const (
	CookieName = "luncur_fwd"
	AuthPath   = "/__luncur/auth"
	HandoffTTL = 60 * time.Second
	SessionTTL = 4 * time.Hour
)

// MintToken signs "appID.expUnix" with HMAC-SHA256. Used for the
// one-click open handoff (60s) and the luncur_fwd cookie (4h). The key is
// per-boot random (server.fwdKey) — a restart just makes users re-click
// open, no state to persist.
func MintToken(key []byte, appID int64, exp time.Time) string {
	payload := fmt.Sprintf("%d.%d", appID, exp.Unix())
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

// VerifyToken checks signature and expiry, returning the app ID.
func VerifyToken(key []byte, token string, now time.Time) (int64, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, false
	}
	want, err := hex.DecodeString(parts[2])
	if err != nil {
		return 0, false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(mac.Sum(nil), want) {
		return 0, false
	}
	appID, err1 := strconv.ParseInt(parts[0], 10, 64)
	expUnix, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || !now.Before(time.Unix(expUnix, 0)) {
		return 0, false
	}
	return appID, true
}

// ProxyTarget returns the in-cluster Service URL for an app. The app
// Service listens on 80 (targetPort = container port); dialing a.Port on
// the ClusterIP hangs because kube-proxy drops non-service ports.
func ProxyTarget(p store.Project, a store.App) *url.URL {
	return &url.URL{Scheme: "http", Host: fmt.Sprintf("%s.%s:80", a.Name, p.Namespace)}
}

type Dependencies struct {
	Repository     repositories.Repository
	Key            func() []byte
	Now            func() time.Time
	ExternalIP     func() string
	Dial           func(ctx context.Context, network, addr string) (net.Conn, error)
	ProxyTargetFn  func(store.Project, store.App) *url.URL
	RateLimitAllow func(ip string) bool
	PublishRoute   func(ctx context.Context, host string, a store.App) error
}

type Service interface {
	ForwardParent(ctx context.Context) string
	ForwardHost(ctx context.Context, p store.Project, a store.App) string
	ResolveForwardHost(ctx context.Context, host string) (store.Project, store.App, bool)
	AppNamespace(ctx context.Context, a store.App) (string, error)
	TunnelAddress(a store.App, env store.Environment) string
	Dial(ctx context.Context, addr string) (net.Conn, error)
	ProxyTarget(p store.Project, a store.App) *url.URL
	Allow(ip string) bool
	MintToken(appID int64, exp time.Time) string
	VerifyToken(token string) (int64, bool)
	MintHandoffToken(appID int64) string
	MintSessionToken(appID int64) string
	PublishRoute(ctx context.Context, p store.Project, a store.App) (string, error)
}

type ForwardService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *ForwardService {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.ExternalIP == nil {
		deps.ExternalIP = func() string { return "" }
	}
	return &ForwardService{deps: deps}
}

// ForwardParent is the DNS parent forward hosts hang under: the custom
// panel domain when set, else the sslip.io fallback.
func (s *ForwardService) ForwardParent(ctx context.Context) string {
	host, err := s.deps.Repository.GetSetting(ctx, "panel_domain")
	if err == nil && host != "" {
		return host
	}
	return s.deps.ExternalIP() + ".sslip.io"
}

func (s *ForwardService) ForwardHost(ctx context.Context, p store.Project, a store.App) string {
	return a.Name + "--" + p.Name + "." + s.ForwardParent(ctx)
}

// ResolveForwardHost resolves a request Host to its project+app when the
// host is a forward host ({app}--{project}.<parent>). Leak-nothing: any
// mismatch is a plain false.
func (s *ForwardService) ResolveForwardHost(ctx context.Context, host string) (store.Project, store.App, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	label, found := strings.CutSuffix(host, "."+s.ForwardParent(ctx))
	if !found || label == "" || strings.Contains(label, ".") {
		return store.Project{}, store.App{}, false
	}
	appName, projName, ok := strings.Cut(label, "--")
	if !ok || appName == "" || projName == "" || strings.Contains(projName, "--") {
		return store.Project{}, store.App{}, false
	}
	p, err := s.deps.Repository.GetProject(ctx, projName)
	if err != nil {
		return store.Project{}, store.App{}, false
	}
	a, err := s.deps.Repository.GetApp(ctx, p.ID, appName)
	if err != nil || (a.Kind != "" && a.Kind != "web") {
		return store.Project{}, store.App{}, false
	}
	return p, a, true
}

func (s *ForwardService) AppNamespace(ctx context.Context, a store.App) (string, error) {
	if a.EnvironmentID != 0 {
		env, err := s.deps.Repository.GetEnvironmentByID(ctx, a.EnvironmentID)
		if err != nil {
			return "", err
		}
		return env.Namespace, nil
	}
	p, err := s.deps.Repository.GetProjectByID(ctx, a.ProjectID)
	if err != nil {
		return "", err
	}
	return p.Namespace, nil
}

func (s *ForwardService) TunnelAddress(a store.App, env store.Environment) string {
	return fmt.Sprintf("%s.%s:80", a.Name, env.Namespace)
}

func (s *ForwardService) Dial(ctx context.Context, addr string) (net.Conn, error) {
	if s.deps.Dial == nil {
		return nil, errors.New("forward dial unavailable")
	}
	return s.deps.Dial(ctx, "tcp", addr)
}

func (s *ForwardService) ProxyTarget(p store.Project, a store.App) *url.URL {
	if s.deps.ProxyTargetFn != nil {
		return s.deps.ProxyTargetFn(p, a)
	}
	return ProxyTarget(p, a)
}

func (s *ForwardService) Allow(ip string) bool {
	if s.deps.RateLimitAllow == nil {
		return true
	}
	return s.deps.RateLimitAllow(ip)
}

func (s *ForwardService) MintToken(appID int64, exp time.Time) string {
	return MintToken(s.deps.Key(), appID, exp)
}

func (s *ForwardService) VerifyToken(token string) (int64, bool) {
	return VerifyToken(s.deps.Key(), token, s.deps.Now())
}

func (s *ForwardService) MintHandoffToken(appID int64) string {
	return s.MintToken(appID, s.deps.Now().Add(HandoffTTL))
}

func (s *ForwardService) MintSessionToken(appID int64) string {
	return s.MintToken(appID, s.deps.Now().Add(SessionTTL))
}

func (s *ForwardService) PublishRoute(ctx context.Context, p store.Project, a store.App) (string, error) {
	host := s.ForwardHost(ctx, p, a)
	if s.deps.PublishRoute != nil {
		if err := s.deps.PublishRoute(ctx, host, a); err != nil {
			return host, err
		}
	}
	return host, nil
}

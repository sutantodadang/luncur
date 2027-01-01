package server

import (
	"context"
	"log"
	"net"
	"net/url"
	"time"

	forwardrepositories "github.com/sutantodadang/luncur/internal/forward/repositories"
	forwardservices "github.com/sutantodadang/luncur/internal/forward/services"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/up"
)

const (
	fwdCookie     = forwardservices.CookieName
	fwdAuthPath   = forwardservices.AuthPath
	fwdHandoffTTL = forwardservices.HandoffTTL
	fwdSessionTTL = forwardservices.SessionTTL
)

func mintFwdToken(key []byte, appID int64, exp time.Time) string {
	return forwardservices.MintToken(key, appID, exp)
}

func verifyFwdToken(key []byte, token string, now time.Time) (int64, bool) {
	return forwardservices.VerifyToken(key, token, now)
}

func fwdProxyTarget(p store.Project, a store.App) *url.URL {
	return forwardservices.ProxyTarget(p, a)
}

func (s *server) newForwardService(st *store.Store) forwardservices.Service {
	return forwardservices.NewService(forwardservices.Dependencies{
		Repository: forwardrepositories.NewStoreForwardRepository(st),
		Key:        func() []byte { return s.fwdKey },
		Now:        func() time.Time { return s.nowFn() },
		ExternalIP: func() string { return s.externalIP },
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return s.fwdDial(ctx, network, addr)
		},
		ProxyTargetFn: func(p store.Project, a store.App) *url.URL {
			return s.fwdProxyTargetFn(p, a)
		},
		RateLimitAllow: func(ip string) bool { return s.loginLimiter.allow(ip) },
		PublishRoute: func(ctx context.Context, host string, a store.App) error {
			if s.kube == nil {
				return nil
			}
			ns, err := s.appNamespace(a)
			if err != nil {
				log.Printf("forward ingress: resolve app namespace: %v", err)
				return err
			}
			obj, err := up.ForwardIngress(host, a.Name, ns)
			if err == nil {
				var objects []render.Object
				objects, err = s.gatewayObjects([]render.Object{obj})
				if err == nil {
					err = s.applyGatewayObjects(ctx, s.systemNamespace, objects)
				}
			}
			if err != nil {
				log.Printf("forward ingress apply: %v", err)
			}
			return err
		},
	})
}

func (s *server) forwardAppFromHost(host string) (store.Project, store.App, bool) {
	return s.forward.ResolveForwardHost(context.Background(), host)
}

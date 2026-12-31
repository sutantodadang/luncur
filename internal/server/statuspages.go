package server

import (
	"context"
	"net"
	"net/http"

	statuspagesrepositories "github.com/sutantodadang/luncur/internal/statuspages/repositories"
	statuspagesservices "github.com/sutantodadang/luncur/internal/statuspages/services"
	"github.com/sutantodadang/luncur/internal/store"
)

const statusLimit = 120

type publicStatus = statuspagesservices.PublicStatus

func (s *server) invalidateStatus() {
	if s.statusPages != nil {
		s.statusPages.Invalidate()
	}
}

func (s *server) setStatusPage(p store.Project, slug, title string, apps []string, enabled bool) (statuspagesrepositories.StatusPage, error) {
	return s.statusPages.Set(context.Background(), statuspagesrepositories.Project{
		ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv,
	}, slug, title, apps, enabled)
}

func (s *server) publicStatusView(ctx context.Context, slug string) (publicStatus, error) {
	return s.statusPages.PublicView(ctx, slug)
}

func (s *server) statusLimited(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		if s.statusLimiter.allow(ip) {
			next(w, r)
			return
		}
		http.Error(w, "too many requests", http.StatusTooManyRequests)
	}
}

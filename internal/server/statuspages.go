package server

import (
	"context"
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

func (s *server) statusLimited(next http.HandlerFunc) http.HandlerFunc {
	return s.statusLimiter.Middleware(next, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
	})
}

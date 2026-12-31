package server

import (
	"context"
	"net/http"

	mlflowproxyrepositories "github.com/sutantodadang/luncur/internal/mlflowproxy/repositories"
	mlflowproxyrouters "github.com/sutantodadang/luncur/internal/mlflowproxy/routers"
	mlflowproxyservices "github.com/sutantodadang/luncur/internal/mlflowproxy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newMLflowProxyService(st *store.Store) mlflowproxyservices.Service {
	return mlflowproxyservices.NewService(mlflowproxyservices.Dependencies{
		Repository: mlflowproxyrepositories.NewStoreMLflowProxyRepository(st),
		AddonNamespace: func(_ context.Context, ad store.Addon) (string, error) {
			return s.addonNamespace(ad)
		},
	})
}

func (s *server) mlflowProxyRouter() *mlflowproxyrouters.Router {
	svc := s.mlflowProxy
	if svc == nil {
		svc = s.newMLflowProxyService(s.st)
	}
	return mlflowproxyrouters.NewRouter(mlflowproxyrouters.Dependencies{
		Service: svc,
		UIUser:  s.uiUser,
	})
}

// handleUIMlflow is kept as a thin compatibility wrapper for the router.
func (s *server) handleUIMlflow(w http.ResponseWriter, r *http.Request, u store.User) {
	s.mlflowProxyRouter().Handle(w, r, u)
}

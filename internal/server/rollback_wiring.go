package server

import (
	"context"

	rollbackrepositories "github.com/sutantodadang/luncur/internal/rollback/repositories"
	rollbackservices "github.com/sutantodadang/luncur/internal/rollback/services"
	"github.com/sutantodadang/luncur/internal/store"
)

var errNoRollbackTarget = rollbackservices.ErrNoRollbackTarget

func (s *server) newRollbackService(st *store.Store) rollbackservices.Service {
	return rollbackservices.NewService(rollbackservices.Dependencies{
		Repository:   rollbackrepositories.NewStoreRollbackRepository(st),
		RegistryHost: s.registryHost,
		Apply: func(ctx context.Context, p rollbackrepositories.Project, env rollbackrepositories.Environment, a rollbackrepositories.App, d rollbackrepositories.Deployment, image string) error {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				return err
			}
			se, err := s.st.GetEnvironmentByID(env.ID)
			if err != nil {
				return err
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				return err
			}
			sd, err := s.st.GetDeployment(d.ID)
			if err != nil {
				return err
			}
			return s.applyImageDeploy(ctx, sp, se, sa, sd, image)
		},
	})
}

func (s *server) rollback(ctx context.Context, p store.Project, env store.Environment, a store.App, u store.User, deployID string) (rollbackrepositories.Deployment, error) {
	return s.rollbacks.Rollback(ctx,
		rollbackrepositories.Project{ID: p.ID, Name: p.Name},
		rollbackrepositories.Environment{ID: env.ID, Name: env.Name, Namespace: env.Namespace},
		rollbackrepositories.App{ID: a.ID, Name: a.Name, Ejected: a.Ejected},
		u.ID, deployID)
}

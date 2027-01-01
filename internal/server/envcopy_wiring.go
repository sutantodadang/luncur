package server

import (
	"context"
	"fmt"
	"net/http"

	envcopyrepositories "github.com/sutantodadang/luncur/internal/envcopy/repositories"
	envcopyrouters "github.com/sutantodadang/luncur/internal/envcopy/routers"
	envcopyservices "github.com/sutantodadang/luncur/internal/envcopy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type envCopySummary = envcopyservices.Summary

func (s *server) newEnvCopyService(st *store.Store) envcopyservices.Service {
	return envcopyservices.NewService(envcopyservices.Dependencies{
		Repository: envcopyrepositories.NewStoreEnvCopyRepository(st),
		CloneAddons: func(ctx context.Context, source, target envcopyrepositories.Environment) (int, []string) {
			se, err := s.st.GetEnvironmentByID(source.ID)
			if err != nil {
				return 0, []string{fmt.Sprintf("get source environment: %v", err)}
			}
			te, err := s.st.GetEnvironmentByID(target.ID)
			if err != nil {
				return 0, []string{fmt.Sprintf("get target environment: %v", err)}
			}
			return s.cloneEnvAddons(ctx, se, te)
		},
	})
}

func (s *server) envCopyDependencies() envcopyrouters.Dependencies {
	return envcopyrouters.Dependencies{
		Service: s.envCopy,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveProjectWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (envcopyrepositories.Project, bool) {
			p, ok := s.requireProjectWrite(w, u, r.PathValue("project"))
			if !ok {
				return envcopyrepositories.Project{}, false
			}
			return envcopyrepositories.Project{ID: p.ID, Name: p.Name}, true
		},
		Flash: flash,
	}
}

func (s *server) copyEnvSetup(ctx context.Context, source, target store.Environment) (envCopySummary, error) {
	return s.envCopy.CopyEnvs(ctx,
		envcopyrepositories.Environment{ID: source.ID, ProjectID: source.ProjectID, Name: source.Name, Namespace: source.Namespace},
		envcopyrepositories.Environment{ID: target.ID, ProjectID: target.ProjectID, Name: target.Name, Namespace: target.Namespace})
}

func (s *server) handleCopyEnvSetup(w http.ResponseWriter, r *http.Request, u store.User) {
	envcopyrouters.HandleAPI(s.envCopyDependencies(), w, r, u)
}

func (s *server) handleUIEnvCopy(w http.ResponseWriter, r *http.Request, u store.User) {
	envcopyrouters.HandleUI(s.envCopyDependencies(), w, r, u)
}

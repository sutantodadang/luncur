package server

import (
	"context"
	"errors"
	"log"
	"net/http"

	redeployrepositories "github.com/sutantodadang/luncur/internal/redeploy/repositories"
	redeployrouters "github.com/sutantodadang/luncur/internal/redeploy/routers"
	redeployservices "github.com/sutantodadang/luncur/internal/redeploy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func mapRedeployHookError(err error) error {
	switch {
	case errors.Is(err, errAppEjected):
		return redeployservices.ErrAppEjected
	case errors.Is(err, errKubeUnavailable):
		return redeployservices.ErrKubeUnavailable
	case errors.Is(err, errBuildUnavailable):
		return redeployservices.ErrBuildUnavailable
	default:
		return err
	}
}

func (s *server) newRedeployService(st *store.Store) redeployservices.Service {
	return redeployservices.NewService(redeployservices.Dependencies{
		Repository: redeployrepositories.NewStoreRedeployRepository(st),
		DeployGit: func(p redeployrepositories.Project, env redeployrepositories.Environment, a redeployrepositories.App, userID int64) (redeployrepositories.Deployment, error) {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				return redeployrepositories.Deployment{}, err
			}
			se, err := s.st.GetEnvironmentByID(env.ID)
			if err != nil {
				return redeployrepositories.Deployment{}, err
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				return redeployrepositories.Deployment{}, err
			}
			sd, err := s.deployGitApp(sp, se, sa, userID)
			if err != nil {
				return redeployrepositories.Deployment{}, mapRedeployHookError(err)
			}
			return redeployrepositories.Deployment{
				ID: sd.ID, AppID: sd.AppID, Seq: sd.Seq, Status: sd.Status, ImageRef: sd.ImageRef,
			}, nil
		},
		ApplyImage: func(ctx context.Context, p redeployrepositories.Project, env redeployrepositories.Environment, a redeployrepositories.App, d redeployrepositories.Deployment, image string) error {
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
			return mapRedeployHookError(s.applyImageDeploy(ctx, sp, se, sa, sd, image))
		},
	})
}

func (s *server) redeployDependencies() redeployrouters.Dependencies {
	return redeployrouters.Dependencies{
		Service: s.redeploys,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveAPI: func(w http.ResponseWriter, r *http.Request, u store.User) (redeployrouters.ResolvedAPI, bool) {
			p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return redeployrouters.ResolvedAPI{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return redeployrouters.ResolvedAPI{}, false
			}
			return redeployrouters.ResolvedAPI{
				Project:     redeployProject(p),
				Environment: redeployEnvironment(env),
				App:         redeployApp(a),
			}, true
		},
		ResolveUI: func(w http.ResponseWriter, r *http.Request, u store.User) (redeployrouters.ResolvedUI, bool) {
			p, ok := s.uiProjectWrite(w, r, u)
			if !ok {
				return redeployrouters.ResolvedUI{}, false
			}
			a, ok := s.uiApp(w, r, p)
			if !ok {
				return redeployrouters.ResolvedUI{}, false
			}
			return redeployrouters.ResolvedUI{Project: redeployProject(p), App: redeployApp(a)}, true
		},
		ResolveUIEnv: func(w http.ResponseWriter, _ redeployrepositories.Project, a redeployrepositories.App) (redeployrepositories.Environment, bool) {
			env, err := redeployrepositories.NewStoreRedeployRepository(s.st).GetEnvironmentByID(context.Background(), a.EnvironmentID)
			if err != nil {
				log.Printf("ui redeploy: get environment: %v", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return redeployrepositories.Environment{}, false
			}
			return env, true
		},
		CheckKube: s.requireKube,
		CheckKubeUI: func(w http.ResponseWriter) bool {
			if s.kube == nil {
				http.Error(w, "kubernetes is not configured", http.StatusServiceUnavailable)
				return false
			}
			return true
		},
		StatusWord: func(d redeployrepositories.Deployment) string {
			return s.deployStatusWord(store.Deployment{ID: d.ID, Status: d.Status})
		},
		AppURL: func(a redeployrepositories.App, env redeployrepositories.Environment, p redeployrepositories.Project) string {
			return s.appURLForEnv(store.App{ID: a.ID, Name: a.Name}, env.Name, p.DefaultEnv)
		},
		Flash: flash,
		RedirectUI: func(w http.ResponseWriter, r *http.Request, p redeployrepositories.Project, a redeployrepositories.App) {
			uiRedirect(w, r,
				store.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv},
				store.App{ID: a.ID, Name: a.Name, EnvironmentID: a.EnvironmentID},
				tabShip)
		},
	}
}

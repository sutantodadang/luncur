package server

import (
	"context"
	"errors"
	"net/http"

	redeployrepositories "github.com/sutantodadang/luncur/internal/redeploy/repositories"
	redeployrouters "github.com/sutantodadang/luncur/internal/redeploy/routers"
	redeployservices "github.com/sutantodadang/luncur/internal/redeploy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

// errNoDeployYet is kept as a compatibility alias for callers/tests.
var errNoDeployYet = redeployservices.ErrNoDeployYet

func redeployProject(p store.Project) redeployrepositories.Project {
	return redeployrepositories.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv}
}

func redeployEnvironment(e store.Environment) redeployrepositories.Environment {
	return redeployrepositories.Environment{ID: e.ID, Name: e.Name, Namespace: e.Namespace}
}

func redeployApp(a store.App) redeployrepositories.App {
	return redeployrepositories.App{
		ID: a.ID, Name: a.Name, EnvironmentID: a.EnvironmentID,
		SourceType: a.SourceType, Ejected: a.Ejected,
	}
}

// redeploy is the shared core of the JSON API and UI handlers, delegating to
// the redeploy service.
func (s *server) redeploy(ctx context.Context, p store.Project, env store.Environment, a store.App, u store.User) (store.Deployment, error) {
	d, err := s.redeploys.Redeploy(ctx, redeployProject(p), redeployEnvironment(env), redeployApp(a), u.ID)
	if err != nil {
		return store.Deployment{}, redeployServerError(err)
	}
	return store.Deployment{ID: d.ID, AppID: d.AppID, Seq: d.Seq, Status: d.Status, ImageRef: d.ImageRef}, nil
}

func redeployServerError(err error) error {
	switch {
	case errors.Is(err, redeployservices.ErrAppEjected):
		return errAppEjected
	case errors.Is(err, redeployservices.ErrNoDeployYet):
		return errNoDeployYet
	case errors.Is(err, redeployservices.ErrKubeUnavailable):
		return errKubeUnavailable
	case errors.Is(err, redeployservices.ErrBuildUnavailable):
		return errBuildUnavailable
	default:
		return err
	}
}

// handleRedeploy is kept as a compatibility wrapper; routes are registered by
// the redeploy router.
func (s *server) handleRedeploy(w http.ResponseWriter, r *http.Request, u store.User) {
	redeployrouters.NewRouter(s.redeployDependencies()).HandleRedeploy(w, r, u)
}

// writeRedeployError is kept as a compatibility wrapper for existing callers.
func (s *server) writeRedeployError(w http.ResponseWriter, err error) {
	redeployrouters.WriteError(w, redeployServiceError(err))
}

func redeployServiceError(err error) error {
	switch {
	case errors.Is(err, errAppEjected):
		return redeployservices.ErrAppEjected
	case errors.Is(err, errNoDeployYet):
		return redeployservices.ErrNoDeployYet
	case errors.Is(err, errKubeUnavailable):
		return redeployservices.ErrKubeUnavailable
	case errors.Is(err, errBuildUnavailable):
		return redeployservices.ErrBuildUnavailable
	default:
		return err
	}
}

// handleUIRedeploy is kept as a compatibility wrapper; routes are registered
// by the redeploy router.
func (s *server) handleUIRedeploy(w http.ResponseWriter, r *http.Request, u store.User) {
	redeployrouters.NewRouter(s.redeployDependencies()).HandleUIRedeploy(w, r, u)
}

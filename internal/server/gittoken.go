package server

import (
	"context"
	"errors"
	"net/http"

	gittokenrouters "github.com/sutantodadang/luncur/internal/gittoken/routers"
	gittokenservices "github.com/sutantodadang/luncur/internal/gittoken/services"
	"github.com/sutantodadang/luncur/internal/store"
)

// errGitTokenNeedsGit is kept as a compatibility alias for callers/tests.
var errGitTokenNeedsGit = gittokenservices.ErrGitTokenNeedsGit

// setGitToken is the shared core of handleSetGitToken and its UI twin,
// delegating to the git token service.
func (s *server) setGitToken(ctx context.Context, a store.App, token string) error {
	err := s.gitTokens.Set(ctx, gitTokenApp(a), token)
	if errors.Is(err, gittokenservices.ErrAppEjected) {
		return errAppEjected
	}
	return err
}

// clearGitToken removes an app's stored git token.
func (s *server) clearGitToken(a store.App) error {
	err := s.gitTokens.Clear(context.Background(), gitTokenApp(a))
	if errors.Is(err, gittokenservices.ErrAppEjected) {
		return errAppEjected
	}
	return err
}

func gitTokenApp(a store.App) gittokenservices.App {
	return gittokenservices.App{ID: a.ID, SourceType: a.SourceType, Ejected: a.Ejected}
}

func (s *server) gitTokenDependencies() gittokenrouters.Dependencies {
	return gittokenrouters.Dependencies{
		Service: s.gitTokens,
		Authed:  s.authed,
		ResolveApp: func(w http.ResponseWriter, r *http.Request, u store.User) (gittokenservices.App, bool) {
			p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return gittokenservices.App{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return gittokenservices.App{}, false
			}
			return gitTokenApp(a), true
		},
	}
}

// handleSetGitToken is kept as a compatibility wrapper for existing callers.
func (s *server) handleSetGitToken(w http.ResponseWriter, r *http.Request, u store.User) {
	gittokenrouters.NewRouter(s.gitTokenDependencies()).HandleSet(w, r, u)
}

// handleDeleteGitToken is kept as a compatibility wrapper for existing callers.
func (s *server) handleDeleteGitToken(w http.ResponseWriter, r *http.Request, u store.User) {
	gittokenrouters.NewRouter(s.gitTokenDependencies()).HandleDelete(w, r, u)
}

// writeGitTokenError is kept as a compatibility wrapper for existing callers.
func (s *server) writeGitTokenError(w http.ResponseWriter, err error) {
	if errors.Is(err, errAppEjected) || errors.Is(err, gittokenservices.ErrAppEjected) {
		err = gittokenservices.ErrAppEjected
	}
	gittokenrouters.WriteError(w, err)
}

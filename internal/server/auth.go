package server

import (
	"context"
	"net/http"

	authrouters "github.com/sutantodadang/luncur/internal/auth/routers"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	authrouters.LoginHandler(s.auth)(w, r)
}

// authed wraps a handler with bearer-token authentication.
func (s *server) authed(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return authrouters.Authed(s.auth, s.aiActorFromContext, next)
}

func (s *server) adminOnly(next func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return authrouters.AdminOnly(s.auth, s.aiActorFromContext, next)
}

func (s *server) aiActorFromContext(ctx context.Context) (store.User, bool) {
	a, ok := ctx.Value(aiActorKey{}).(*aiActor)
	if !ok {
		return store.User{}, false
	}
	return a.user, true
}

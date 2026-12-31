// Package routers registers the MLflow UI proxy route and serves its requests.
package routers

import (
	"errors"
	"log"
	"net/http"
	"net/http/httputil"

	"github.com/sutantodadang/luncur/internal/mlflowproxy/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type Dependencies struct {
	Service services.Service
	UIUser  func(*http.Request) (store.User, bool)
}

type Router struct {
	deps Dependencies
}

func NewRouter(d Dependencies) *Router {
	return &Router{deps: d}
}

func (rt *Router) RegisterRoutes(mux *http.ServeMux) {
	mlflowProxy := func(w http.ResponseWriter, r *http.Request) {
		u, ok := rt.deps.UIUser(r)
		if !ok {
			http.Redirect(w, r, "/ui/login", http.StatusSeeOther)
			return
		}
		rt.Handle(w, r, u)
	}
	mux.HandleFunc("GET /ui/mlflow/{ns}/{name}/{rest...}", mlflowProxy)
	mux.HandleFunc("POST /ui/mlflow/{ns}/{name}/{rest...}", mlflowProxy)
}

// Handle reverse-proxies /ui/mlflow/{ns}/{name}/* to the mlflow addon's
// in-cluster service. mlflow serves its UI, API and health endpoint under the
// same prefix (--static-prefix, set at render time), so paths forward
// unchanged. The route is keyed by namespace, which is immutable, so links
// survive project renames. Same leak-nothing membership rule as uiProject;
// CSRF is covered by the SameSite=Strict session cookie (mlflow's own POSTs
// carry no panel token).
func (rt *Router) Handle(w http.ResponseWriter, r *http.Request, u store.User) {
	target, err := rt.deps.Service.Resolve(r.Context(), r.PathValue("ns"), r.PathValue("name"), u)
	if errors.Is(err, services.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("ui mlflow: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
}

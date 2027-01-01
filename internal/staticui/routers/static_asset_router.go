// Package routers registers the embedded UI static asset route.
package routers

import (
	"bytes"
	"net/http"
	"time"

	"github.com/sutantodadang/luncur/internal/staticui/services"
)

type Dependencies struct {
	Service services.Service
}

type Router struct {
	deps Dependencies
}

func NewRouter(d Dependencies) *Router {
	return &Router{deps: d}
}

func (rt *Router) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /ui/static/{file}", rt.Handle)
}

// Handle serves /ui/static/{file} without auth, since the login page needs
// its stylesheet before a session exists.
func (rt *Router) Handle(w http.ResponseWriter, r *http.Request) {
	asset, err := rt.deps.Service.Asset(r.PathValue("file"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", asset.ContentType)
	w.Header().Set("Cache-Control", asset.CacheControl)
	if asset.ETag != "" {
		w.Header().Set("ETag", asset.ETag)
	}
	http.ServeContent(w, r, asset.Name, time.Time{}, bytes.NewReader(asset.Data))
}

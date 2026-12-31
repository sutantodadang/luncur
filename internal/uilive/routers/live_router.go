// Package routers writes live UI partial snapshot responses.
package routers

import (
	"log"
	"net/http"

	uiliveservices "github.com/sutantodadang/luncur/internal/uilive/services"
)

type Dependencies struct {
	Service  uiliveservices.Service
	Template uiliveservices.Template
}

type Router struct {
	deps Dependencies
}

func NewRouter(d Dependencies) *Router {
	return &Router{deps: d}
}

// RenderLive writes a full set of named partial regions as one coherent
// snapshot, marking it non-cacheable and never leaking the full page shell.
func (rt *Router) RenderLive(w http.ResponseWriter, page string, data any) {
	body, err := rt.deps.Service.Render(rt.deps.Template, page, data)
	if err != nil {
		log.Print(err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(uiliveservices.LiveHeader, uiliveservices.LiveValue)
	_, _ = w.Write(body)
}

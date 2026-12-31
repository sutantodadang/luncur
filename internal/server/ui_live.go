package server

import (
	"net/http"

	uiliverouters "github.com/sutantodadang/luncur/internal/uilive/routers"
	uiliveservices "github.com/sutantodadang/luncur/internal/uilive/services"
)

var defaultUILive = uiliveservices.NewService()

func (s *server) uiLiveService() uiliveservices.Service {
	if s.uiLive == nil {
		return defaultUILive
	}
	return s.uiLive
}

// uiLiveRequest is kept as a compatibility shim for package callers.
func uiLiveRequest(r *http.Request) bool {
	return defaultUILive.IsLiveRequest(r)
}

// renderUILive delegates live snapshot rendering to the layered live router.
func (s *server) renderUILive(w http.ResponseWriter, page string, data any) {
	uiliverouters.NewRouter(uiliverouters.Dependencies{
		Service:  s.uiLiveService(),
		Template: s.tmpl,
	}).RenderLive(w, page, data)
}

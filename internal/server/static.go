package server

import (
	"embed"
	"net/http"

	staticuirouters "github.com/sutantodadang/luncur/internal/staticui/routers"
	staticuiservices "github.com/sutantodadang/luncur/internal/staticui/services"
)

//go:embed static/*.css static/*.js static/*.woff2
var staticFS embed.FS

var defaultUIStatic = newUIStaticService()

func newUIStaticService() staticuiservices.Service {
	return staticuiservices.NewService(staticuiservices.Dependencies{Assets: staticFS})
}

// staticHash is kept as a compatibility shim for package callers.
func staticHash() string {
	return defaultUIStatic.Hash()
}

func (s *server) uiStaticService() staticuiservices.Service {
	if s.staticUI == nil {
		return defaultUIStatic
	}
	return s.staticUI
}

func (s *server) uiStaticRouter() *staticuirouters.Router {
	return staticuirouters.NewRouter(staticuirouters.Dependencies{Service: s.uiStaticService()})
}

func (s *server) handleUIStatic(w http.ResponseWriter, r *http.Request) {
	s.uiStaticRouter().Handle(w, r)
}

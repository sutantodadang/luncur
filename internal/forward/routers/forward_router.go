// Package routers registers forward tunnel API, host proxy and UI open routes.
package routers

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/sutantodadang/luncur/internal/forward/services"
	"github.com/sutantodadang/luncur/internal/store"
)

const envRoutePrefix = "/v1/projects/{project}/"

type Dependencies struct {
	Service          services.Service
	Authed           func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage           func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveEnv       func(http.ResponseWriter, *http.Request, store.User) (store.Project, store.Environment, bool)
	ResolveApp       func(http.ResponseWriter, store.Project, store.Environment, string) (store.App, bool)
	ResolveUIProject func(http.ResponseWriter, *http.Request, store.User) (store.Project, bool)
	ResolveUIApp     func(http.ResponseWriter, *http.Request, store.Project) (store.App, bool)
}

type Router struct {
	deps Dependencies
}

func NewRouter(d Dependencies) *Router {
	return &Router{deps: d}
}

func (rt *Router) RegisterRoutes(mux *http.ServeMux) {
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/forward", rt.deps.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, env, ok := rt.deps.ResolveEnv(w, r, u)
		if !ok {
			return
		}
		a, ok := rt.deps.ResolveApp(w, p, env, r.PathValue("app"))
		if !ok {
			return
		}
		if a.Kind != "" && a.Kind != "web" {
			writeError(w, http.StatusConflict, "no_service", "only web apps have a Service to forward to")
			return
		}
		if q := r.URL.Query().Get("port"); q != "" {
			n, err := strconv.Atoi(q)
			if err != nil || n != a.Port {
				writeError(w, http.StatusBadRequest, "bad_port", fmt.Sprintf("app only serves port %d", a.Port))
				return
			}
		}
		if !strings.EqualFold(r.Header.Get("Upgrade"), "luncur-tunnel/1") {
			writeError(w, http.StatusBadRequest, "bad_upgrade", "expected Upgrade: luncur-tunnel/1")
			return
		}

		addr := rt.deps.Service.TunnelAddress(a, env)
		backend, err := rt.deps.Service.Dial(r.Context(), addr)
		if err != nil {
			log.Printf("forward dial %s: %v", addr, err)
			writeError(w, http.StatusBadGateway, "dial_failed", "could not reach the app's service")
			return
		}

		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			backend.Close()
			log.Printf("forward hijack: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "connection cannot be tunneled")
			return
		}
		defer conn.Close()
		defer backend.Close()

		// A buffered-write error surfaces at the checked Flush below.
		_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: luncur-tunnel/1\r\nConnection: Upgrade\r\n\r\n")
		if err := buf.Flush(); err != nil {
			return
		}

		done := make(chan struct{}, 2)
		go func() { _, _ = io.Copy(backend, buf); done <- struct{}{} }()
		go func() { _, _ = io.Copy(conn, backend); done <- struct{}{} }()
		<-done
	}))

	mux.HandleFunc("GET /ui/projects/{project}/apps/{app}/open", rt.deps.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := rt.deps.ResolveUIProject(w, r, u)
		if !ok {
			return
		}
		a, ok := rt.deps.ResolveUIApp(w, r, p)
		if !ok {
			return
		}
		if a.Kind != "" && a.Kind != "web" {
			http.Error(w, "only web apps can be opened", http.StatusConflict)
			return
		}
		if strings.Contains(a.Name, "--") || strings.Contains(p.Name, "--") {
			http.Error(w, "names containing -- cannot use one-click open; use: luncur forward", http.StatusBadRequest)
			return
		}
		host, err := rt.deps.Service.PublishRoute(r.Context(), p, a)
		if err != nil {
			http.Error(w, "could not publish forward route", http.StatusBadGateway)
			return
		}
		tok := rt.deps.Service.MintHandoffToken(a.ID)
		http.Redirect(w, r, "http://"+host+services.AuthPath+"?t="+url.QueryEscape(tok), http.StatusSeeOther)
	}))
}

// HandleForwardHost serves every request whose Host is a forward host:
// the auth handoff sets the cookie; everything else needs the cookie and
// is reverse-proxied to the app's Service.
func (rt *Router) HandleForwardHost(w http.ResponseWriter, r *http.Request, p store.Project, a store.App) {
	svc := rt.deps.Service
	if r.URL.Path == services.AuthPath {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		if !svc.Allow(ip) {
			http.Error(w, "too many attempts, retry later", http.StatusTooManyRequests)
			return
		}
		appID, ok := svc.VerifyToken(r.URL.Query().Get("t"))
		if !ok || appID != a.ID {
			http.Error(w, "invalid or expired link — reopen from the luncur panel", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     services.CookieName,
			Value:    svc.MintSessionToken(a.ID),
			Path:     "/",
			HttpOnly: true,
			Secure:   r.TLS != nil,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   int(services.SessionTTL.Seconds()),
		})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	ck, err := r.Cookie(services.CookieName)
	if err != nil {
		http.Error(w, "not signed in — use the open button in the luncur panel", http.StatusUnauthorized)
		return
	}
	appID, ok := svc.VerifyToken(ck.Value)
	if !ok || appID != a.ID {
		http.Error(w, "session expired — reopen from the luncur panel", http.StatusUnauthorized)
		return
	}
	// ProxyTarget is a pinned pure function (p.Namespace, a.Name) — resolve
	// the app's real environment namespace here (the caller that actually has
	// a) and pass it through via a Project copy, so develop/staging/preview
	// apps proxy to their own namespace instead of always the project's
	// default/production one.
	ns, err := svc.AppNamespace(r.Context(), a)
	if err != nil {
		log.Printf("forward proxy: resolve app namespace: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	targetProject := p
	targetProject.Namespace = ns
	httputil.NewSingleHostReverseProxy(svc.ProxyTarget(targetProject, a)).ServeHTTP(w, r)
}

// routeEnv registers a pattern (with envRoutePrefix) under both its legacy
// path and an explicit-env twin, matching server.routeEnv.
func routeEnv(mux *http.ServeMux, pattern string, handler http.HandlerFunc) {
	mux.HandleFunc(pattern, handler)
	method, path, ok := strings.Cut(pattern, " ")
	if !ok || !strings.HasPrefix(path, envRoutePrefix) {
		panic("routeEnv: pattern must be \"METHOD " + envRoutePrefix + "...\": " + pattern)
	}
	envPath := envRoutePrefix + "envs/{env}/" + strings.TrimPrefix(path, envRoutePrefix)
	mux.HandleFunc(method+" "+envPath, handler)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

package server

import (
	"context"
	"encoding/json"
	"net/http"

	applicationsrepositories "github.com/sutantodadang/luncur/internal/applications/repositories"
	applicationsrouters "github.com/sutantodadang/luncur/internal/applications/routers"
	applicationsservices "github.com/sutantodadang/luncur/internal/applications/services"
	"github.com/sutantodadang/luncur/internal/auth/repositories"
	authrouters "github.com/sutantodadang/luncur/internal/auth/routers"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	historyrouters "github.com/sutantodadang/luncur/internal/history/routers"
	historyservices "github.com/sutantodadang/luncur/internal/history/services"
	"github.com/sutantodadang/luncur/internal/kube"
	uiliverouters "github.com/sutantodadang/luncur/internal/uilive/routers"
	uiliveservices "github.com/sutantodadang/luncur/internal/uilive/services"
)

type NativeScope struct {
	Project     string   `json:"project"`
	Environment string   `json:"environment"`
	Namespace   string   `json:"namespace"`
	Kinds       []string `json:"kinds,omitempty"`
}

type NativeDeps struct {
	Kube          *kube.Client
	Access        authservices.AccessService
	Scopes        []NativeScope
	Subscriptions uiliveservices.SubscriptionService
	History       historyservices.HistoryService
	Version       string
	ExternalIP    string
}

type nativeRequestKey struct{}

func nativeRequest(ctx context.Context) *http.Request {
	r, _ := ctx.Value(nativeRequestKey{}).(*http.Request)
	return r
}

// NewNativeHandler serves the stateless native dashboard profile without a
// SQLite store, backup loop, sealer, SSH receiver or embedded controllers.
func NewNativeHandler(d NativeDeps) (http.Handler, error) {
	if d.Access == nil {
		if d.Kube != nil && d.Kube.RestConfig() != nil {
			d.Access = authservices.NewKubernetesAccessService(repositories.NewKubernetesIdentityRepository(d.Kube.RestConfig()))
		} else {
			d.Access = authservices.NewKubernetesAccessService(nil)
		}
	}
	if d.Subscriptions == nil {
		d.Subscriptions = uiliveservices.NewSubscriptionService()
	}
	allowed := map[string]bool{}
	for _, s := range d.Scopes {
		if s.Namespace != "" {
			allowed[s.Namespace] = true
		}
	}
	appService := applicationsservices.NewNativeApplicationService(func(ctx context.Context, scope authservices.Scope) (applicationsrepositories.Repository, error) {
		if len(allowed) > 0 && !allowed[scope.Namespace] {
			return nil, authservices.ErrForbidden
		}
		r := nativeRequest(ctx)
		if r == nil {
			return nil, authservices.ErrUnauthenticated
		}
		dyn, err := d.Access.Authorize(ctx, r, scope)
		if err != nil {
			return nil, err
		}
		return &applicationsrepositories.KubernetesRepository{Client: dyn}, nil
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","profile":"native"}`))
	})
	authrouters.RegisterNativeAccessRoutes(mux, authrouters.NativeAccessDependencies{Access: d.Access})
	applicationsrouters.RegisterRoutes(mux, applicationsrouters.Dependencies{Service: appService, Access: d.Access})
	uiliverouters.RegisterEventsRoutes(mux, uiliverouters.EventsDependencies{Subscriptions: d.Subscriptions, Access: d.Access})
	if d.History != nil {
		historyrouters.RegisterRoutes(mux, historyrouters.Dependencies{Service: d.History, Access: d.Access})
	}
	mux.HandleFunc("GET /ui/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"profile": "native",
			"scopes":  d.Scopes,
			"notice":  "Native profile: use the scoped API or kubectl; legacy-only extensions are unavailable.",
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), nativeRequestKey{}, r)))
	}), nil
}

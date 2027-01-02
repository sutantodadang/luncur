package server

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	applicationsrepositories "github.com/sutantodadang/luncur/internal/applications/repositories"
	applicationsrouters "github.com/sutantodadang/luncur/internal/applications/routers"
	applicationsservices "github.com/sutantodadang/luncur/internal/applications/services"
	"github.com/sutantodadang/luncur/internal/auth/repositories"
	authrouters "github.com/sutantodadang/luncur/internal/auth/routers"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	historyrouters "github.com/sutantodadang/luncur/internal/history/routers"
	historyservices "github.com/sutantodadang/luncur/internal/history/services"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/native"
	staticuirouters "github.com/sutantodadang/luncur/internal/staticui/routers"
	uiliverouters "github.com/sutantodadang/luncur/internal/uilive/routers"
	uiliveservices "github.com/sutantodadang/luncur/internal/uilive/services"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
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
	Registry      *metrics.Registry
	Health        *NativeHealth
	Context       context.Context
	Version       string
	ExternalIP    string
}

type nativeRequestKey struct{}

func nativeRequest(ctx context.Context) *http.Request {
	r, _ := ctx.Value(nativeRequestKey{}).(*http.Request)
	return r
}

// scopedAccessService enforces the administrator-configured namespace scope
// before delegating to the caller-bound Kubernetes authorization service.
type scopedAccessService struct {
	base   authservices.AccessService
	scopes map[string]NativeScope
}

func (s *scopedAccessService) Authorize(ctx context.Context, r *http.Request, scope authservices.Scope) (dynamic.Interface, error) {
	configured, ok := s.scopes[scope.Namespace]
	if !ok {
		return nil, authservices.ErrForbidden
	}
	if len(configured.Kinds) > 0 && scope.Resource != "" && !scopeAllowsResource(configured.Kinds, scope.Resource) {
		return nil, authservices.ErrForbidden
	}
	return s.base.Authorize(ctx, r, scope)
}

func scopeAllowsResource(kinds []string, resource string) bool {
	resource = strings.ToLower(resource)
	singular := strings.TrimSuffix(resource, "s")
	for _, kind := range kinds {
		k := strings.ToLower(strings.TrimSpace(kind))
		if k == "*" || k == resource || k == singular {
			return true
		}
	}
	return false
}

type publishingRepository struct {
	applicationsrepositories.Repository
	publish func(namespace string)
}

func (r *publishingRepository) Change(ctx context.Context, req applicationsrepositories.ChangeRequest) (*unstructured.Unstructured, error) {
	obj, err := r.Repository.Change(ctx, req)
	if err == nil && r.publish != nil {
		r.publish(req.Scope.Namespace)
	}
	return obj, err
}

type nativeUIApp struct {
	Name               string
	UID                string
	ResourceVersion    string
	Generation         int64
	ObservedGeneration int64
	Image              string
	Kind               string
	Phase              string
	Desired            int64
	Replicas           int64
	Available          int64
	Stale              bool
	Conditions         string
}

type nativeUIScope struct {
	Project     string
	Environment string
	Namespace   string
	Apps        []nativeUIApp
	Error       string
}

var nativeUITemplate = template.Must(template.New("native-dashboard").Parse(`<!doctype html>
<html lang="en" class="dark" data-theme="dark">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>luncur native dashboard</title>
<script>document.documentElement.dataset.theme = localStorage.getItem("luncur-theme") || "dark";</script>
<link rel="stylesheet" href="/ui/static/app.css?v={{.AssetHash}}">
<link rel="stylesheet" href="/ui/static/responsive.css?v={{.AssetHash}}">
</head>
<body class="bg-bg text-ink min-h-screen antialiased font-sans">
<main id="native-dashboard" class="mx-auto max-w-6xl p-4 md:p-8">
  <header class="mb-6 flex flex-wrap items-baseline justify-between gap-2">
    <h1 class="text-2xl font-semibold text-inkhi">luncur<span class="text-signal">_</span> <span class="text-base font-normal text-muted">native dashboard</span></h1>
    <p class="font-mono text-xs text-muted">stateless profile / Kubernetes authoritative</p>
  </header>
  {{if .Notice}}<p id="native-error" role="alert" class="mb-4 rounded border border-fail bg-panel p-3 text-sm text-fail">{{.Notice}}</p>{{end}}
  {{range .Scopes}}
  <section class="mb-6 rounded border border-line bg-panel p-4" data-scope="{{.Namespace}}">
    <div class="mb-3 flex flex-wrap items-baseline justify-between gap-2">
      <h2 class="text-lg font-semibold text-inkhi">{{.Project}} / {{.Environment}}</h2>
      <span class="font-mono text-xs text-muted">{{.Namespace}}</span>
    </div>
    {{if .Error}}<p class="rounded border border-warn/40 bg-warn/10 p-3 text-sm text-warn">{{.Error}}</p>{{else if .Apps}}
    {{$scope := .}}
    <div class="table-scroll overflow-x-auto">
    <table class="w-full text-left text-sm">
      <thead><tr class="border-b border-line text-xs uppercase text-muted"><th class="p-2">Application</th><th class="p-2">Phase</th><th class="p-2">Ready</th><th class="p-2">Generation</th><th class="p-2">Image</th><th class="p-2">UID</th><th class="p-2">Actions</th></tr></thead>
      <tbody>
      {{range .Apps}}
      <tr class="border-b border-line/60" id="app-{{$scope.Namespace}}-{{.Name}}" data-app="{{.Name}}" data-app-uid="{{.UID}}">
        <td class="p-2 font-medium text-inkhi"><a class="underline decoration-line hover:text-signal" href="#app-{{$scope.Namespace}}-{{.Name}}">{{.Name}}</a><br><a class="font-mono text-[11px] text-muted hover:text-inkhi" href="/v1/native/{{$scope.Namespace}}/applications/{{.Name}}">API view</a></td>
        <td class="p-2"><span class="status-pill status-{{if eq .Phase "Ready"}}live{{else if eq .Phase "Failed"}}failed{{else}}deploying{{end}}">{{if .Phase}}{{.Phase}}{{else}}Unknown{{end}}</span>{{if .Stale}} <span class="text-xs text-warn">stale</span>{{end}}</td>
        <td class="p-2 font-mono">{{.Available}}/{{.Desired}}</td>
        <td class="p-2 font-mono">{{.ObservedGeneration}}/{{.Generation}}</td>
        <td class="p-2 font-mono break-all">{{.Image}}</td>
        <td class="p-2 font-mono text-xs text-muted break-all">{{.UID}}</td>
        <td class="p-2 align-top">
          <form method="post" action="/ui/namespaces/{{$scope.Namespace}}/apps/{{.Name}}/deploy" class="mb-2 flex flex-wrap items-center gap-1" data-action="deploy">
            <input type="hidden" name="uid" value="{{.UID}}">
            <input type="hidden" name="rv" value="{{.ResourceVersion}}">
            <label class="sr-only" for="image-{{$scope.Namespace}}-{{.Name}}">Image</label>
            <input id="image-{{$scope.Namespace}}-{{.Name}}" name="image" value="{{.Image}}" required class="rounded border border-line bg-bg px-1 py-0.5 font-mono text-xs text-ink" style="max-width:10rem">
            <button type="submit" class="rounded border border-line px-2 py-0.5 text-xs text-inkhi hover:border-signal">Deploy</button>
          </form>
          <form method="post" action="/ui/namespaces/{{$scope.Namespace}}/apps/{{.Name}}/scale" class="flex flex-wrap items-center gap-1" data-action="scale">
            <input type="hidden" name="uid" value="{{.UID}}">
            <input type="hidden" name="rv" value="{{.ResourceVersion}}">
            <label class="sr-only" for="replicas-{{$scope.Namespace}}-{{.Name}}">Replicas</label>
            <input id="replicas-{{$scope.Namespace}}-{{.Name}}" name="replicas" type="number" min="0" max="1000" value="{{.Replicas}}" class="w-20 rounded border border-line bg-bg px-1 py-0.5 font-mono text-xs text-ink">
            <button type="submit" class="rounded border border-line px-2 py-0.5 text-xs text-inkhi hover:border-signal">Scale</button>
          </form>
        </td>
      </tr>
      {{end}}
      </tbody>
    </table>
    </div>
    {{else}}
    <p class="text-sm text-muted">No native Applications in scope. Create or inspect them with kubectl.</p>
    {{end}}
  </section>
  {{end}}
  <footer class="mt-8 font-mono text-xs text-muted">Legacy-only extensions require compatibility mode. Write actions use scoped conditional Kubernetes requests.</footer>
</main>
<script>
(function(){
  const connections = window.__nativeSSE || (window.__nativeSSE = new Map());
  let refreshing = false;
  let refreshAgain = false;
  function captureState(root) {
    const fields = [];
    const forms = [];
    const active = document.activeElement;
    let focus = null;
    if (active && root.contains(active) && ["INPUT", "TEXTAREA", "SELECT"].includes(active.tagName)) {
      const row = active.closest("[data-app-uid]");
      focus = {
        uid: row ? row.getAttribute("data-app-uid") : "",
        name: active.getAttribute("name") || "",
        type: active.getAttribute("type") || "",
        start: typeof active.selectionStart === "number" ? active.selectionStart : null,
        end: typeof active.selectionEnd === "number" ? active.selectionEnd : null
      };
    }
    root.querySelectorAll("[data-app-uid]").forEach(row => {
      const uid = row.getAttribute("data-app-uid") || "";
      row.querySelectorAll("input, textarea, select").forEach(el => {
        if (el.type === "hidden" || el.disabled || el.readOnly) return;
        if (el.value !== el.defaultValue) {
          fields.push({uid, name: el.getAttribute("name") || "", value: el.value});
        }
      });
      row.querySelectorAll("form").forEach(form => {
        const dirty = Array.from(form.querySelectorAll("input, textarea, select")).some(el =>
          el.type !== "hidden" && !el.disabled && !el.readOnly && el.value !== el.defaultValue);
        if (!dirty) return;
        const hidden = {};
        form.querySelectorAll('input[type="hidden"]').forEach(el => {
          hidden[el.getAttribute("name") || ""] = el.value;
        });
        forms.push({uid, action: form.getAttribute("action") || "", hidden});
      });
    });
    return {fields, forms, focus};
  }
  function restoreState(root, state) {
    const fieldMap = new Map(state.fields.map(f => [f.uid + "\u0000" + f.name, f]));
    const rowByUID = new Map(Array.from(root.querySelectorAll("[data-app-uid]")).map(row => [row.getAttribute("data-app-uid") || "", row]));
    rowByUID.forEach((row, uid) => {
      row.querySelectorAll("input, textarea, select").forEach(el => {
        const saved = fieldMap.get(uid + "\u0000" + (el.getAttribute("name") || ""));
        if (saved) el.value = saved.value;
      });
    });
    state.forms.forEach(saved => {
      const row = rowByUID.get(saved.uid);
      if (!row) return;
      const form = Array.from(row.querySelectorAll("form")).find(f => (f.getAttribute("action") || "") === saved.action);
      if (!form) return;
      form.querySelectorAll('input[type="hidden"]').forEach(el => {
        const name = el.getAttribute("name") || "";
        if (Object.prototype.hasOwnProperty.call(saved.hidden, name)) el.value = saved.hidden[name];
      });
    });
    if (state.focus) {
      const row = rowByUID.get(state.focus.uid);
      const el = row && Array.from(row.querySelectorAll("input, textarea, select")).find(e =>
        (e.getAttribute("name") || "") === state.focus.name && (e.getAttribute("type") || "") === state.focus.type);
      if (el) {
        el.focus();
        if (state.focus.start !== null && typeof el.setSelectionRange === "function") {
          try { el.setSelectionRange(state.focus.start, state.focus.end); } catch (_) {}
        }
      }
    }
  }
  async function refresh(){
    if (refreshing) {
      refreshAgain = true;
      return;
    }
    refreshing = true;
    try {
      const response = await fetch(location.pathname, {credentials: "same-origin", cache: "no-store"});
      if (!response.ok) return;
      const doc = new DOMParser().parseFromString(await response.text(), "text/html");
      const next = doc.getElementById("native-dashboard");
      const current = document.getElementById("native-dashboard");
      if (next && current) {
        const state = captureState(current);
        current.replaceWith(next);
        restoreState(next, state);
        connect();
      }
    } catch (_) {
    } finally {
      refreshing = false;
      if (refreshAgain) {
        refreshAgain = false;
        refresh();
      }
    }
  }
  function connect(){
    document.querySelectorAll("[data-scope]").forEach(section => {
      const ns = section.getAttribute("data-scope");
      if (!ns || connections.has(ns)) return;
      const events = new EventSource("/v1/native/" + encodeURIComponent(ns) + "/events");
      connections.set(ns, events);
      const reload = () => refresh();
      events.addEventListener("invalidate", reload);
      events.addEventListener("reset", reload);
    });
  }
  connect();
})();
</script>
</body>
</html>
`))

func writeNativeAuthError(w http.ResponseWriter, err error) {
	status := http.StatusServiceUnavailable
	msg := "authorization unavailable"
	switch {
	case errors.Is(err, authservices.ErrUnauthenticated):
		status, msg = http.StatusUnauthorized, "authentication required"
	case errors.Is(err, authservices.ErrForbidden):
		status, msg = http.StatusForbidden, "forbidden"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><title>luncur</title><link rel="stylesheet" href="/ui/static/app.css"></head><body class="bg-bg text-ink p-8"><h1 class="text-xl font-semibold">` + template.HTMLEscapeString(msg) + `</h1><p class="mt-2 text-sm text-muted">Use a Kubernetes bearer credential authorized for this native scope.</p></body></html>`))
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
	scopeMap := map[string]NativeScope{}
	for _, s := range d.Scopes {
		if s.Namespace != "" {
			if s.Project == "" {
				s.Project = s.Namespace
			}
			if s.Environment == "" {
				s.Environment = "default"
			}
			scopeMap[s.Namespace] = s
		}
	}
	access := &scopedAccessService{base: d.Access, scopes: scopeMap}
	if d.Subscriptions == nil {
		d.Subscriptions = uiliveservices.NewSubscriptionService()
	}
	publish, _ := d.Subscriptions.(interface{ Publish(namespace, kind string) })
	reg := d.Registry
	if reg == nil {
		reg = metrics.NewRegistry()
	}
	streams := metrics.NewStreams(reg)
	health := d.Health
	if health == nil {
		health = NewNativeHealth()
	}
	allowed := map[string]bool{}
	for ns := range scopeMap {
		allowed[ns] = true
	}
	appService := applicationsservices.NewNativeApplicationService(func(ctx context.Context, scope authservices.Scope) (applicationsrepositories.Repository, error) {
		if !allowed[scope.Namespace] {
			return nil, authservices.ErrForbidden
		}
		r := nativeRequest(ctx)
		if r == nil {
			return nil, authservices.ErrUnauthenticated
		}
		dyn, err := access.Authorize(ctx, r, scope)
		if err != nil {
			return nil, err
		}
		repo := &applicationsrepositories.KubernetesRepository{Client: dyn}
		if publish != nil {
			return &publishingRepository{Repository: repo, publish: func(namespace string) { publish.Publish(namespace, "invalidate") }}, nil
		}
		return repo, nil
	})

	// Feed namespace-scoped invalidations from the shared Kubernetes watch.
	ctx := d.Context
	if ctx == nil {
		ctx = context.Background()
	}
	var dyn dynamic.Interface
	if d.Kube != nil {
		_, dyn = d.Kube.Clients()
	}
	if publish != nil && dyn != nil && len(allowed) > 0 {
		health.SetCacheSynced(false)
		var wg sync.WaitGroup
		var mu sync.Mutex
		failed := false
		for ns := range allowed {
			ns := ns
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						mu.Lock()
						failed = true
						mu.Unlock()
					}
				}()
				factory := dynamicinformer.NewFilteredDynamicSharedInformerFactory(dyn, 0, ns, nil)
				inf := factory.ForResource(native.ApplicationGVR).Informer()
				handler := func(any) { publish.Publish(ns, "invalidate") }
				_, _ = inf.AddEventHandler(cache.ResourceEventHandlerFuncs{
					AddFunc: func(obj any) { handler(obj) },
					UpdateFunc: func(old, new any) {
						oldU, ok1 := old.(metav1.Object)
						newU, ok2 := new.(metav1.Object)
						if !ok1 || !ok2 || oldU.GetResourceVersion() != newU.GetResourceVersion() {
							handler(new)
						}
					},
					DeleteFunc: func(obj any) { handler(obj) },
				})
				factory.Start(ctx.Done())
				if !cache.WaitForCacheSync(ctx.Done(), inf.HasSynced) {
					mu.Lock()
					failed = true
					mu.Unlock()
				}
			}()
		}
		go func() {
			wg.Wait()
			mu.Lock()
			ok := !failed
			mu.Unlock()
			health.SetCacheSynced(ok)
		}()
		go func() {
			<-ctx.Done()
			health.BeginDrain()
		}()
	} else {
		health.SetCacheSynced(true)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /livez", health.Handler())
	mux.Handle("GET /readyz", health.Handler())
	mux.Handle("GET /startupz", health.Handler())
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, ready, reason := health.status(); !ready {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"` + reason + `","profile":"native"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok","profile":"native"}`))
	})
	mux.Handle("GET /metrics", reg.Handler())
	authrouters.RegisterNativeAccessRoutes(mux, authrouters.NativeAccessDependencies{Access: access})
	applicationsrouters.RegisterRoutes(mux, applicationsrouters.Dependencies{Service: appService, Access: access})
	uiliverouters.RegisterEventsRoutes(mux, uiliverouters.EventsDependencies{Subscriptions: d.Subscriptions, Access: access, Streams: streams})
	// Always register the scoped routes so an unconfigured provider returns an
	// explicit disabled response instead of an indistinguishable 404.
	historyrouters.RegisterRoutes(mux, historyrouters.Dependencies{Service: d.History, Access: access})
	staticuirouters.NewRouter(staticuirouters.Dependencies{Service: defaultUIStatic}).RegisterRoutes(mux)

	mux.HandleFunc("GET /ui/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		scopes := make([]NativeScope, 0, len(d.Scopes))
		seen := map[string]bool{}
		for _, s := range d.Scopes {
			if s.Namespace != "" && !seen[s.Namespace] {
				seen[s.Namespace] = true
				scopes = append(scopes, s)
			}
		}
		if len(scopes) == 0 {
			writeNativeAuthError(w, authservices.ErrForbidden)
			return
		}
		var viewScopes []nativeUIScope
		var firstErr error
		allowedAny := false
		for _, sc := range scopes {
			scope := authservices.Scope{Namespace: sc.Namespace, Group: native.Group, Resource: "applications", Verb: "list"}
			if _, err := access.Authorize(r.Context(), r, scope); err != nil {
				firstErr = err
				if errors.Is(err, authservices.ErrUnauthenticated) || errors.Is(err, authservices.ErrUnavailable) {
					writeNativeAuthError(w, err)
					return
				}
				continue
			}
			allowedAny = true
			project, env := sc.Project, sc.Environment
			if project == "" {
				project = sc.Namespace
			}
			if env == "" {
				env = "default"
			}
			uiScope := nativeUIScope{Project: project, Environment: env, Namespace: sc.Namespace}
			page, err := appService.List(r.Context(), scope, "", 200)
			if err != nil {
				if errors.Is(err, authservices.ErrUnauthenticated) || errors.Is(err, authservices.ErrUnavailable) {
					writeNativeAuthError(w, err)
					return
				}
				if !errors.Is(err, authservices.ErrForbidden) {
					uiScope.Error = "Unable to read Applications in this scope."
				}
				viewScopes = append(viewScopes, uiScope)
				continue
			}
			for _, a := range page.Items {
				var cond []string
				for _, raw := range a.Conditions {
					if m, ok := raw.(map[string]any); ok {
						if reason, _ := m["reason"].(string); reason != "" {
							if msg, _ := m["message"].(string); msg != "" {
								cond = append(cond, reason+": "+msg)
							} else {
								cond = append(cond, reason)
							}
						}
					}
				}
				uiScope.Apps = append(uiScope.Apps, nativeUIApp{
					Name: a.Name, UID: a.UID, ResourceVersion: a.ResourceVersion,
					Generation: a.Generation, ObservedGeneration: a.ObservedGeneration,
					Image: a.Image, Kind: a.Kind, Phase: a.Phase,
					Desired: a.DesiredReplicas, Replicas: a.Replicas, Available: a.AvailableReplicas,
					Stale: a.Stale, Conditions: strings.Join(cond, "; "),
				})
			}
			viewScopes = append(viewScopes, uiScope)
		}
		if !allowedAny {
			if firstErr == nil {
				firstErr = authservices.ErrForbidden
			}
			writeNativeAuthError(w, firstErr)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = nativeUITemplate.Execute(w, struct {
			Scopes    []nativeUIScope
			Notice    string
			AssetHash string
		}{Scopes: viewScopes, Notice: r.URL.Query().Get("error"), AssetHash: staticHash()})
	})
	uiAction := func(action string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ns, name := r.PathValue("namespace"), r.PathValue("name")
			if _, err := access.Authorize(r.Context(), r, authservices.Scope{
				Namespace: ns, Group: native.Group, Resource: "applications", Verb: "patch", Name: name,
			}); err != nil {
				writeNativeAuthError(w, err)
				return
			}
			if err := r.ParseForm(); err != nil {
				http.Error(w, "invalid form", http.StatusBadRequest)
				return
			}
			payload := map[string]any{}
			operation := action
			switch action {
			case "deploy":
				payload["image"] = strings.TrimSpace(r.FormValue("image"))
			case "scale":
				replicas, err := strconv.Atoi(strings.TrimSpace(r.FormValue("replicas")))
				if err != nil {
					http.Redirect(w, r, "/ui/?error="+url.QueryEscape("replicas must be an integer"), http.StatusSeeOther)
					return
				}
				payload["replicas"] = replicas
			default:
				http.NotFound(w, r)
				return
			}
			_, err := appService.Change(r.Context(), applicationsservices.Change{
				Scope:           authservices.Scope{Namespace: ns, Group: native.Group, Resource: "applications", Verb: "patch", Name: name},
				UID:             r.FormValue("uid"),
				ResourceVersion: r.FormValue("rv"),
				Operation:       operation,
				Payload:         payload,
			})
			if err != nil {
				http.Redirect(w, r, "/ui/?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
				return
			}
			http.Redirect(w, r, "/ui/", http.StatusSeeOther)
		}
	}
	mux.HandleFunc("POST /ui/namespaces/{namespace}/apps/{name}/deploy", uiAction("deploy"))
	mux.HandleFunc("POST /ui/namespaces/{namespace}/apps/{name}/scale", uiAction("scale"))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), nativeRequestKey{}, r)))
	})
	return metrics.ObserveHTTP(reg, handler), nil
}

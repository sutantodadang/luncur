package nativedashboard

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sync"

	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativebuild"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"
)

// Config defines explicit namespace boundaries; there is no cluster-wide watch.
type Config struct {
	Namespace      string
	BuildNamespace string
	IncludeJobs    bool
	MaxClients     int
}

// Validate checks namespace and concurrent stream limits before connecting.
func (c Config) Validate() error {
	if len(validation.IsDNS1123Label(c.Namespace)) != 0 || (c.BuildNamespace != "" && len(validation.IsDNS1123Label(c.BuildNamespace)) != 0) {
		return fmt.Errorf("valid application namespace and optional build namespace are required")
	}
	if c.MaxClients < 1 || c.MaxClients > 1024 {
		return fmt.Errorf("maximum clients must be between 1 and 1024")
	}
	return nil
}

type resource struct {
	source   source
	gvr      schema.GroupVersionResource
	selector string
}

func resources(c Config) []resource {
	r := []resource{
		{source: source{Kind: applications, Namespace: c.Namespace}, gvr: native.ApplicationGVR},
		{source: source{Kind: releases, Namespace: c.Namespace}, gvr: native.ReleaseGVR},
		{source: source{Kind: deployments, Namespace: c.Namespace}, gvr: schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}, selector: "app.kubernetes.io/managed-by=luncur-native"},
	}
	if c.IncludeJobs {
		r = append(r,
			resource{source: source{Kind: cronjobs, Namespace: c.Namespace}, gvr: schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}, selector: "app.kubernetes.io/managed-by=luncur-native"},
			resource{source: source{Kind: jobs, Namespace: c.Namespace}, gvr: schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}, selector: "app.kubernetes.io/managed-by in (luncur-native,luncur-native-job-cli)"},
		)
	}
	if c.BuildNamespace != "" {
		r = append(r, resource{source: source{Kind: builds, Namespace: c.BuildNamespace}, gvr: nativebuild.BuildGVR})
	}
	return r
}

// Dashboard has one shared watch/cache per resource, not one per HTTP client.
type Dashboard struct {
	hub           *hub
	informers     []cache.SharedIndexInformer
	registrations []cache.ResourceEventHandlerRegistration
	kinds         []string
	scope         []resource
	reg           *metrics.Registry
	m             *dashboardMetrics
}

// New constructs the read-only dashboard with its own metrics registry.
func New(client dynamic.Interface, cfg Config) (*Dashboard, error) {
	return NewWithMetrics(client, cfg, metrics.NewRegistry())
}

// NewWithMetrics lets the caller share a registry with Kubernetes transport
// instrumentation and serve it on the configured metrics listener.
func NewWithMetrics(client dynamic.Interface, cfg Config, reg *metrics.Registry) (*Dashboard, error) {
	if client == nil {
		return nil, fmt.Errorf("dashboard requires a Kubernetes client")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if reg == nil {
		return nil, fmt.Errorf("dashboard requires a metrics registry")
	}
	res := resources(cfg)
	sources := make([]source, 0, len(res))
	for _, r := range res {
		sources = append(sources, r.source)
	}
	m := newDashboardMetrics(reg)
	d := &Dashboard{hub: newHubWithMetrics(sources, cfg.MaxClients, m), scope: res, reg: reg, m: m}
	for _, r := range res {
		i, registration, err := d.informer(client, r)
		if err != nil {
			return nil, err
		}
		d.informers = append(d.informers, i)
		d.registrations = append(d.registrations, registration)
		d.kinds = append(d.kinds, r.source.Kind)
	}
	return d, nil
}

// Metrics exposes this dashboard's Prometheus text endpoint.
func (d *Dashboard) Metrics() http.Handler { return d.reg.Handler() }

func boolPtr(v bool) *bool { return &v }

func (d *Dashboard) informer(client dynamic.Interface, r resource) (cache.SharedIndexInformer, cache.ResourceEventHandlerRegistration, error) {
	ri := client.Resource(r.gvr).Namespace(r.source.Namespace)
	kind := r.source.Kind
	health := &watchHealth{hub: d.hub, kind: kind, m: d.m}
	lw := &cache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
			o.LabelSelector = r.selector
			list, err := ri.List(ctx, o)
			if err != nil && ctx.Err() == nil {
				health.failed()
			}
			return list, err
		},
		WatchFuncWithContext: func(ctx context.Context, o metav1.ListOptions) (watch.Interface, error) {
			o.LabelSelector = r.selector
			w, err := ri.Watch(ctx, o)
			if err != nil {
				if ctx.Err() == nil {
					health.failed()
				}
				return nil, err
			}
			return health.wrap(ctx, w), nil
		},
	}
	i := cache.NewSharedIndexInformer(cache.ToListWatcherWithWatchListSemantics(lw, client), &unstructured.Unstructured{}, 0, cache.Indexers{})
	if err := i.SetTransform(func(obj any) (any, error) {
		switch u := obj.(type) {
		case *unstructured.Unstructured:
			return project(kind, u), nil
		case *projected:
			return u, nil
		default:
			return nil, fmt.Errorf("unexpected informer object type %T", obj)
		}
	}); err != nil {
		return nil, nil, err
	}
	if err := i.SetWatchErrorHandlerWithContext(func(_ context.Context, _ *cache.Reflector, err error) {
		health.failed()
		log.Printf("native dashboard watch %s/%s: %v", r.source.Namespace, kind, err)
	}); err != nil {
		return nil, nil, err
	}
	upsert := func(obj any) {
		if p, ok := obj.(*projected); ok && validRow(p.Row, kind, r.source.Namespace) {
			d.hub.upsert(p.Row)
		}
	}
	remove := func(obj any) {
		if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
			obj = tomb.Obj
		}
		if p, ok := obj.(*projected); ok && validRow(p.Row, kind, r.source.Namespace) {
			d.hub.remove(p.Row)
		}
	}
	reg, err := i.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: upsert,
		UpdateFunc: func(old, next any) {
			if p, ok := next.(*projected); ok && validRow(p.Row, kind, r.source.Namespace) {
				upsert(next)
			} else {
				remove(old)
			}
		},
		DeleteFunc: remove,
	})
	return i, reg, err
}

// Run starts the watches and closes subscribers on shutdown. Initial sync is
// reported independently for each source so a missing optional CRD is visible.
func (d *Dashboard) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for n, i := range d.informers {
		wg.Add(2)
		go func() { defer wg.Done(); i.RunWithContext(ctx) }()
		// The handler registration's sync, not merely the store's sync,
		// ensures every initial object was projected into the hub.
		reg := d.registrations[n]
		kind := d.kinds[n]
		go func() {
			defer wg.Done()
			if cache.WaitForCacheSync(ctx.Done(), reg.HasSynced) {
				d.hub.updateSource(kind, boolPtr(true), nil, nil)
			}
		}()
	}
	<-ctx.Done()
	d.hub.close()
	wg.Wait()
}

// watchHealth serializes old-watch closure vs new-watch establishment. A
// normal watch timeout moves to Reconnecting; errors mark it Unavailable.
type watchHealth struct {
	mu    sync.Mutex
	hub   *hub
	kind  string
	epoch uint64
	m     *dashboardMetrics
}

func (h *watchHealth) failed() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.m != nil {
		h.m.watchErrors.With(h.kind).Inc()
	}
	h.hub.updateSource(h.kind, nil, boolPtr(false), boolPtr(true))
}
func (h *watchHealth) wrap(ctx context.Context, w watch.Interface) watch.Interface {
	h.mu.Lock()
	h.epoch++
	id := h.epoch
	if h.m != nil {
		h.m.watchConnections.With(h.kind).Inc()
	}
	h.hub.updateSource(h.kind, nil, boolPtr(true), boolPtr(false))
	h.mu.Unlock()
	wrapped := &observedWatch{delegate: w, done: make(chan struct{}), events: make(chan watch.Event)}
	go func() {
		defer func() {
			wrapped.Stop()
			h.mu.Lock()
			if h.epoch == id {
				h.hub.updateSource(h.kind, nil, boolPtr(false), nil)
			}
			h.mu.Unlock()
			close(wrapped.events)
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wrapped.done:
				return
			case e, ok := <-w.ResultChan():
				if !ok {
					return
				}
				if e.Type == watch.Error {
					h.mu.Lock()
					if h.epoch == id {
						h.hub.updateSource(h.kind, nil, boolPtr(false), boolPtr(true))
					}
					h.mu.Unlock()
				}
				select {
				case wrapped.events <- e:
				case <-wrapped.done:
					return
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return wrapped
}

type observedWatch struct {
	delegate watch.Interface
	done     chan struct{}
	events   chan watch.Event
	once     sync.Once
}

func (w *observedWatch) Stop()                          { w.once.Do(func() { close(w.done); w.delegate.Stop() }) }
func (w *observedWatch) ResultChan() <-chan watch.Event { return w.events }

package native

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"sync"
	"time"

	"github.com/sutantodadang/luncur/internal/metrics"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/csaupgrade"
	"k8s.io/client-go/util/workqueue"
)

// Controller is deliberately namespace-scoped. The watches are shared across
// applications and workers; there is no goroutine, polling loop or database
// per application. Work only starts after the informer caches have synced.
type Controller struct {
	client    dynamic.Interface
	namespace string
	routes    bool
	workers   int
	queue     workqueue.TypedRateLimitingInterface[string]
	reg       *metrics.Registry
	m         *metrics.ControllerMetrics
	mu        sync.Mutex
	rollouts  map[string]rolloutState
}

// New constructs a controller with its own metrics registry.
func New(client dynamic.Interface, namespace string, routes bool, workers int) (*Controller, error) {
	return NewWithMetrics(client, namespace, routes, workers, metrics.NewRegistry())
}

// NewWithMetrics lets the caller share a registry with Kubernetes transport
// instrumentation and serve it on the configured metrics listener.
func NewWithMetrics(client dynamic.Interface, namespace string, routes bool, workers int, reg *metrics.Registry) (*Controller, error) {
	if client == nil || namespace == "" || workers < 1 || workers > 32 {
		return nil, fmt.Errorf("native controller needs a client, namespace and 1–32 workers")
	}
	if reg == nil {
		return nil, fmt.Errorf("native controller needs a metrics registry")
	}
	c := &Controller{client: client, namespace: namespace, routes: routes, workers: workers, queue: workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]())}
	c.initMetrics(reg)
	return c, nil
}

func (c *Controller) Run(ctx context.Context) error {
	return c.run(ctx, nil)
}

// RunWithReady runs the controller and calls ready only after every informer
// cache has synced and workers are about to start.
func (c *Controller) RunWithReady(ctx context.Context, ready func()) error {
	return c.run(ctx, ready)
}

func (c *Controller) run(ctx context.Context, ready func()) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer c.queue.ShutDown()
	apps := dynamicinformer.NewFilteredDynamicSharedInformerFactory(c.client, 0, c.namespace, nil)
	// Only cache our children, not every workload in a busy namespace.
	children := dynamicinformer.NewFilteredDynamicSharedInformerFactory(c.client, 0, c.namespace, func(o *metav1.ListOptions) { o.LabelSelector = managedLabel + "=" + manager })
	ai := apps.ForResource(ApplicationGVR).Informer()
	if err := c.onWatchError(ai); err != nil {
		return err
	}
	if err := ai.AddIndexers(cache.Indexers{releaseIndex: indexReleaseReference}); err != nil {
		return err
	}
	releases := apps.ForResource(ReleaseGVR).Informer()
	if err := c.onWatchError(releases); err != nil {
		return err
	}
	enqueueRelease := func(obj any) { c.enqueueRelease(ai.GetIndexer(), obj) }
	if _, err := releases.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: enqueueRelease,
		UpdateFunc: func(old, new any) {
			a, ok := old.(*unstructured.Unstructured)
			b, ok2 := new.(*unstructured.Unstructured)
			if ok && ok2 && (a.GetUID() != b.GetUID() || a.GetGeneration() != b.GetGeneration() || !reflect.DeepEqual(a.GetDeletionTimestamp(), b.GetDeletionTimestamp())) {
				enqueueRelease(b)
			}
		},
		DeleteFunc: enqueueRelease,
	}); err != nil {
		return err
	}
	if _, err := ai.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    c.enqueueApp,
		DeleteFunc: c.enqueueApp,
		UpdateFunc: func(old, new any) {
			a, ok := old.(*unstructured.Unstructured)
			b, ok2 := new.(*unstructured.Unstructured)
			if ok && ok2 && (a.GetUID() != b.GetUID() || a.GetGeneration() != b.GetGeneration() || !reflect.DeepEqual(a.GetDeletionTimestamp(), b.GetDeletionTimestamp())) {
				c.enqueueApp(b)
			}
		},
	}); err != nil {
		return err
	}
	gvrs := []schema.GroupVersionResource{deploymentGVR, serviceGVR, hpaGVR, cronGVR, pdbGVR}
	if c.routes {
		gvrs = append(gvrs, routeGVR)
	}
	synced := []cache.InformerSynced{ai.HasSynced, releases.HasSynced}
	for _, gvr := range gvrs {
		inf := children.ForResource(gvr).Informer()
		if err := c.onWatchError(inf); err != nil {
			return err
		}
		if _, err := inf.AddEventHandler(cache.ResourceEventHandlerFuncs{AddFunc: c.enqueueChild, UpdateFunc: func(old, new any) { c.enqueueChild(old); c.enqueueChild(new) }, DeleteFunc: c.enqueueChild}); err != nil {
			return err
		}
		synced = append(synced, inf.HasSynced)
	}
	apps.Start(ctx.Done())
	children.Start(ctx.Done())
	defer func() { cancel(); apps.Shutdown(); children.Shutdown() }()
	syncCtx, stopSync := context.WithTimeout(ctx, time.Minute)
	defer stopSync()
	syncStart := time.Now()
	if !cache.WaitForCacheSync(syncCtx.Done(), synced...) {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("native controller: informer sync failed")
	}
	c.m.InformerSynced(time.Since(syncStart))
	if ready != nil {
		ready()
	}
	var wg sync.WaitGroup
	for i := 0; i < c.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c.process(ctx) {
			}
		}()
	}
	<-ctx.Done()
	c.queue.ShutDown()
	wg.Wait()
	return nil
}

func (c *Controller) onWatchError(inf cache.SharedIndexInformer) error {
	return inf.SetWatchErrorHandlerWithContext(func(context.Context, *cache.Reflector, error) {
		c.m.WatchError()
	})
}

func (c *Controller) enqueueApp(obj any) {
	// Serialize deletion cleanup with reconciliation of the same name. A
	// delete event may arrive while a status write is still in flight.
	if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = tomb.Obj
	}
	if app, ok := obj.(*unstructured.Unstructured); ok && app.GetNamespace() == c.namespace {
		c.queue.Add(app.GetName())
		c.m.SetQueueDepth(c.queue.Len())
	}
}
func (c *Controller) enqueueChild(obj any) {
	if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = tomb.Obj
	}
	child, ok := obj.(*unstructured.Unstructured)
	if !ok || child.GetNamespace() != c.namespace {
		return
	}
	ref := metav1.GetControllerOf(child)
	if ref != nil && ref.APIVersion == APIVersion && ref.Kind == Kind {
		c.queue.Add(ref.Name)
		c.m.SetQueueDepth(c.queue.Len())
	}
}
func (c *Controller) process(ctx context.Context) bool {
	key, shutdown := c.queue.Get()
	if shutdown {
		return false
	}
	defer func() {
		c.queue.Done(key)
		c.m.SetQueueDepth(c.queue.Len())
	}()
	if ctx.Err() != nil {
		c.queue.Forget(key)
		return false
	}
	// Bound a stuck API call; retries use exponential backoff with global rate limiting.
	op, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	start := time.Now()
	err := c.reconcile(op, key)
	elapsed := time.Since(start)
	c.m.WorkqueueProcess(elapsed)
	result := "success"
	if errors.Is(err, errRemovalPending) && ctx.Err() == nil {
		result = "requeue"
		c.queue.Forget(key)
		c.queue.AddAfter(key, time.Second)
		c.m.Reconcile(result, elapsed)
	} else if err != nil && ctx.Err() == nil {
		result = "error"
		log.Printf("native reconcile %s/%s: %v", c.namespace, key, err)
		c.queue.AddRateLimited(key)
		c.m.Reconcile(result, elapsed)
	} else {
		c.queue.Forget(key)
		c.m.Reconcile(result, elapsed)
	}
	return true
}

func (c *Controller) resource(gvr schema.GroupVersionResource) dynamic.ResourceInterface {
	return c.client.Resource(gvr).Namespace(c.namespace)
}

func (c *Controller) reconcile(ctx context.Context, name string) error {
	// Read live spec, not a stale informer snapshot. Writes are guarded by the
	// parent's resourceVersion; child ownership is verified before every write.
	app, err := c.resource(ApplicationGVR).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		c.forgetRollout(name)
		return nil
	}
	if err != nil {
		return err
	}
	if app.GetDeletionTimestamp() != nil {
		c.forgetRollout(name)
		return nil
	}
	spec, err := decodeSpec(app, c.routes)
	if err != nil {
		return c.setStatus(ctx, app, state{phase: "Failed", reason: "InvalidSpec", message: err.Error()})
	}
	if spec.ReleaseRef != nil {
		image, failure, resolveErr := c.resolveRelease(ctx, *spec.ReleaseRef)
		if image == "" {
			return errors.Join(resolveErr, c.setStatus(ctx, app, failure))
		}
		spec.Image = image
	}
	var st state
	if spec.Rollout != nil && spec.Kind != "cron" {
		st, err = c.reconcileRollout(ctx, app)
	} else {
		st, err = c.reconcileChildren(ctx, app, spec)
	}
	if errors.Is(err, errRemovalPending) {
		return errors.Join(err, c.setStatus(ctx, app, state{phase: "Progressing", reason: "RemovalPending", message: "Waiting for previously managed resource to be removed"}.resolved(spec)))
	}
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		statusErr := c.setStatus(ctx, app, state{phase: "Failed", reason: "ReconcileError", message: "Unable to reconcile owned resources; inspect operator logs"}.resolved(spec))
		return errors.Join(err, statusErr)
	}
	return c.setStatus(ctx, app, st.resolved(spec))
}

func (c *Controller) reconcileChildren(ctx context.Context, app *unstructured.Unstructured, s Spec) (state, error) {
	if s.Kind == "cron" {
		// The CRD forbids converting a Deployment into a CronJob. Also guard
		// against out-of-band or stale children so both cannot run together.
		if _, err := c.resource(deploymentGVR).Get(ctx, childName(app), metav1.GetOptions{}); err == nil {
			return state{}, fmt.Errorf("refusing scheduled workload with conflicting Deployment")
		} else if !apierrors.IsNotFound(err) {
			return state{}, err
		}
		if _, err := c.apply(ctx, cronGVR, app, renderCronJob(app, s)); err != nil {
			return state{}, err
		}
		if s.Cron.Suspended {
			return state{phase: "Suspended", reason: "ScheduleSuspended", message: "Kubernetes CronJob is suspended; existing Jobs are not cancelled"}, nil
		}
		return state{phase: "Ready", reason: "ScheduleConfigured", message: "Kubernetes CronJob schedule configured; inspect Job status for execution results"}, nil
	}
	// Remove disruption protection before reducing the replica floor to one
	// or zero. Never delete an unrelated budget; ownership is UID-scoped.
	if !disruptionBudgetRequired(s) {
		if err := c.remove(ctx, pdbGVR, app); err != nil {
			return state{}, err
		}
	}
	// Stop the old autoscaler before resuming manual replica ownership.
	if s.Scaling == nil {
		if err := c.remove(ctx, hpaGVR, app); err != nil {
			return state{}, err
		}
	}
	dep, err := c.apply(ctx, deploymentGVR, app, renderDeployment(app, s))
	if err != nil {
		return state{}, err
	}
	if s.Scaling != nil {
		if _, err = c.apply(ctx, hpaGVR, app, renderHPA(app, s)); err != nil {
			return state{}, err
		}
	}
	if disruptionBudgetRequired(s) {
		if _, err = c.apply(ctx, pdbGVR, app, renderPDB(app)); err != nil {
			return state{}, err
		}
	}
	// Remove a route before its Service to avoid dangling traffic on kind change.
	if c.routes && s.Route == nil {
		if err = c.remove(ctx, routeGVR, app); err != nil {
			return state{}, err
		}
	}
	if s.Kind == "web" {
		if _, err = c.apply(ctx, serviceGVR, app, renderService(app, s)); err != nil {
			return state{}, err
		}
	} else {
		if err = c.remove(ctx, serviceGVR, app); err != nil {
			return state{}, err
		}
	}
	st := deploymentState(dep, s)
	if s.Route != nil {
		route, e := c.apply(ctx, routeGVR, app, renderRoute(app, s))
		if e != nil {
			return state{}, e
		}
		if st.phase == "Ready" && !routeReady(route, s.Route) {
			st.phase = "Progressing"
			st.reason = "RoutePending"
			st.message = "Waiting for Gateway to accept route and resolve references"
		}
	}
	return st, nil
}

// Create is conditional on absence; SSA is used for updates so Kubernetes
// defaults, Service cluster IPs, autoscaler-owned replicas and unrelated
// fields are preserved. Never force ownership of existing third-party fields.
// resourceVersion prevents applying to a replacement object between GET and
// PATCH; the UID precondition likewise protects deletes.
func (c *Controller) apply(ctx context.Context, gvr schema.GroupVersionResource, app, desired *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	r := c.resource(gvr)
	// Remember the desired payload, including removed fields. Checking both the
	// hash and live fields avoids issuing an SSA write for every status event,
	// while still repairing drift or applying intentional spec removals.
	payload, err := json.Marshal(desired.Object)
	if err != nil {
		return nil, err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(payload))
	desired.SetAnnotations(map[string]string{Group + "/desired-hash": hash})
	existing, err := r.Get(ctx, desired.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired, metav1.CreateOptions{FieldManager: manager})
	}
	if err != nil {
		return nil, err
	}
	if !ownedBy(existing, app) {
		return nil, fmt.Errorf("refusing to adopt %s %s: not controlled by application UID %s", gvr.Resource, existing.GetName(), app.GetUID())
	}
	if existing.GetDeletionTimestamp() != nil {
		return nil, fmt.Errorf("waiting for terminating %s %s", gvr.Resource, existing.GetName())
	}
	if existing.GetAnnotations()[Group+"/desired-hash"] == hash && containsDesired(existing.Object, desired.Object) {
		return existing, nil
	}
	// A successful POST records an Update manager, not an Apply manager.
	// Even with the same name these are separate owners in SSA. Migrate
	// only our own create-time ownership before changing desired fields;
	// the Kubernetes helper includes the observed resourceVersion in the
	// patch, preserving other managers and rejecting concurrent writes.
	for _, entry := range existing.GetManagedFields() {
		if entry.Manager != manager || entry.Operation != metav1.ManagedFieldsOperationUpdate || entry.Subresource != "" {
			continue
		}
		upgrade, upgradeErr := csaupgrade.UpgradeManagedFieldsPatch(existing, sets.New(manager), manager)
		if upgradeErr != nil {
			return nil, fmt.Errorf("prepare %s %s field ownership: %w", gvr.Resource, existing.GetName(), upgradeErr)
		}
		if len(upgrade) != 0 {
			existing, err = r.Patch(ctx, desired.GetName(), types.JSONPatchType, upgrade, metav1.PatchOptions{FieldManager: manager})
			if err != nil {
				return nil, err
			}
			if !ownedBy(existing, app) || existing.GetDeletionTimestamp() != nil {
				return nil, fmt.Errorf("ownership or lifecycle changed for %s %s during field migration", gvr.Resource, desired.GetName())
			}
		}
		break
	}
	desired.SetResourceVersion(existing.GetResourceVersion())
	payload, err = json.Marshal(desired.Object)
	if err != nil {
		return nil, err
	}
	return r.Patch(ctx, desired.GetName(), types.ApplyPatchType, payload, metav1.PatchOptions{FieldManager: manager})
}

var errRemovalPending = errors.New("owned resource removal pending")

func (c *Controller) remove(ctx context.Context, gvr schema.GroupVersionResource, app *unstructured.Unstructured) error {
	r := c.resource(gvr)
	obj, err := r.Get(ctx, childName(app), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !ownedBy(obj, app) {
		return nil
	} // unrelated resource is never deleted
	if obj.GetDeletionTimestamp() != nil {
		return errRemovalPending
	}
	uid, rv := obj.GetUID(), obj.GetResourceVersion()
	err = r.Delete(ctx, obj.GetName(), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// Requeue until deletion is visible before applying a conflicting change.
	return errRemovalPending
}

// Kubernetes defaults add fields to the live object. Compare recursively only
// the fields in our desired representation; hash changes trigger SSA when a
// previously managed field is removed. Do not mutate an informer object.
func containsDesired(actual, desired any) bool {
	switch want := desired.(type) {
	case map[string]any:
		got, ok := actual.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range want {
			a, exists := got[k]
			if !exists || !containsDesired(a, v) {
				return false
			}
		}
		return true
	case []any:
		got, ok := actual.([]any)
		if !ok || len(got) != len(want) {
			return false
		}
		for i, v := range want {
			if !containsDesired(got[i], v) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(actual, desired)
	}
}

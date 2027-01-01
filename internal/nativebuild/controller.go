package nativebuild

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/native"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
)

type Controller struct {
	client dynamic.Interface
	cfg    Config
	queue  workqueue.TypedRateLimitingInterface[string]
	reg    *metrics.Registry
	m      *metrics.ControllerMetrics
}

// New constructs a controller with its own metrics registry.
func New(client dynamic.Interface, cfg Config) (*Controller, error) {
	return NewWithMetrics(client, cfg, metrics.NewRegistry())
}

// NewWithMetrics lets the caller share a registry with Kubernetes transport
// instrumentation and serve it on the configured metrics listener.
func NewWithMetrics(client dynamic.Interface, cfg Config, reg *metrics.Registry) (*Controller, error) {
	if client == nil {
		return nil, fmt.Errorf("build controller requires a Kubernetes client")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if reg == nil {
		return nil, fmt.Errorf("build controller needs a metrics registry")
	}
	c := &Controller{client: client, cfg: cfg, queue: workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]())}
	c.initMetrics(reg)
	return c, nil
}

// Run uses one shared watch per resource and a bounded workqueue, independent of the
// number of running builds. The Kubernetes Job controller runs the actual work.
func (c *Controller) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer c.queue.ShutDown()
	builds := dynamicinformer.NewFilteredDynamicSharedInformerFactory(c.client, 0, c.cfg.Namespace, nil)
	jobs := dynamicinformer.NewFilteredDynamicSharedInformerFactory(c.client, 0, c.cfg.Namespace, func(o *metav1.ListOptions) { o.LabelSelector = managedLabel + "=" + manager })
	bi := builds.ForResource(BuildGVR).Informer()
	ji := jobs.ForResource(jobGVR).Informer()
	if err := c.onWatchError(bi); err != nil {
		return err
	}
	if err := c.onWatchError(ji); err != nil {
		return err
	}
	if _, err := bi.AddEventHandler(cache.ResourceEventHandlerFuncs{AddFunc: c.enqueueBuild, UpdateFunc: func(old, next any) {
		a, ok := old.(*unstructured.Unstructured)
		b, ok2 := next.(*unstructured.Unstructured)
		if ok && ok2 && changed(a, b) {
			c.enqueueBuild(b)
		}
	}}); err != nil {
		return err
	}
	if _, err := ji.AddEventHandler(cache.ResourceEventHandlerFuncs{AddFunc: c.enqueueJob, UpdateFunc: func(old, next any) { c.enqueueJob(old); c.enqueueJob(next) }, DeleteFunc: c.enqueueJob}); err != nil {
		return err
	}
	builds.Start(ctx.Done())
	jobs.Start(ctx.Done())
	defer func() { cancel(); builds.Shutdown(); jobs.Shutdown() }()
	syncCtx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	syncStart := time.Now()
	if !cache.WaitForCacheSync(syncCtx.Done(), bi.HasSynced, ji.HasSynced) {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("build controller informer sync failed")
	}
	c.m.InformerSynced(time.Since(syncStart))
	var wg sync.WaitGroup
	for i := 0; i < c.cfg.Workers; i++ {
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

func (c *Controller) enqueueBuild(o any) {
	if b, ok := o.(*unstructured.Unstructured); ok && b.GetNamespace() == c.cfg.Namespace {
		c.queue.Add(b.GetName())
		c.m.SetQueueDepth(c.queue.Len())
	}
}
func (c *Controller) enqueueJob(o any) {
	if tomb, ok := o.(cache.DeletedFinalStateUnknown); ok {
		o = tomb.Obj
	}
	j, ok := o.(*unstructured.Unstructured)
	if !ok || j.GetNamespace() != c.cfg.Namespace {
		return
	}
	ref := metav1.GetControllerOf(j)
	if ref != nil && ref.APIVersion == native.APIVersion && ref.Kind == Kind {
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
	op, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	start := time.Now()
	err := c.reconcile(op, key)
	elapsed := time.Since(start)
	c.m.WorkqueueProcess(elapsed)
	if err != nil && ctx.Err() == nil {
		log.Printf("native build reconcile %s/%s: %v", c.cfg.Namespace, key, err)
		c.queue.AddRateLimited(key)
		c.m.Reconcile("error", elapsed)
	} else {
		c.queue.Forget(key)
		c.m.Reconcile("success", elapsed)
	}
	return true
}
func (c *Controller) resource(gvr schema.GroupVersionResource) dynamic.ResourceInterface {
	return c.client.Resource(gvr).Namespace(c.cfg.Namespace)
}

type state struct {
	phase, reason, message, repository, jobName, jobUID, image string
}

func readState(b *unstructured.Unstructured) state {
	get := func(key string) string { s, _, _ := unstructured.NestedString(b.Object, "status", key); return s }
	return state{phase: get("phase"), reason: get("reason"), message: get("message"), repository: get("repository"), jobName: get("jobName"), jobUID: get("jobUID"), image: get("image")}
}
func (s state) terminal() bool { return s.phase == "Succeeded" || s.phase == "Failed" }
func (s state) fail(reason, message string) state {
	s.phase, s.reason, s.message, s.image = "Failed", reason, message, ""
	return s
}
func (c *Controller) setStatus(ctx context.Context, b *unstructured.Unstructured, s state) (*unstructured.Unstructured, error) {
	status := map[string]any{"phase": s.phase, "observedGeneration": b.GetGeneration()}
	for k, v := range map[string]string{"reason": s.reason, "message": s.message, "repository": s.repository, "jobName": s.jobName, "jobUID": s.jobUID, "image": s.image} {
		if v != "" {
			status[k] = v
		}
	}
	old, _, _ := unstructured.NestedMap(b.Object, "status")
	if reflect.DeepEqual(old, status) {
		return b, nil
	}
	next := b.DeepCopy()
	if err := unstructured.SetNestedMap(next.Object, status, "status"); err != nil {
		return nil, err
	}
	return c.resource(BuildGVR).UpdateStatus(ctx, next, metav1.UpdateOptions{})
}

func (c *Controller) reconcile(ctx context.Context, name string) error {
	b, err := c.resource(BuildGVR).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if b.GetDeletionTimestamp() != nil {
		return nil
	}
	s := readState(b)
	wasTerminal := s.terminal()
	created := b.GetCreationTimestamp().Time
	if created.IsZero() {
		created = time.Now()
	}
	j, err := c.resource(jobGVR).Get(ctx, jobName(b), metav1.GetOptions{})
	missing := apierrors.IsNotFound(err)
	if err != nil && !missing {
		return err
	}
	if s.terminal() {
		if !missing && ownedJob(j, b) && s.jobUID == string(j.GetUID()) {
			return c.armTTL(ctx, j)
		}
		return nil
	}
	finish := func(next state) error {
		_, err := c.setStatus(ctx, b, next)
		if err != nil {
			return err
		}
		if !wasTerminal && next.terminal() {
			result := "succeeded"
			if next.phase == "Failed" {
				result = "failed"
			}
			c.m.Build(result, time.Since(created))
		}
		// Persist the result before letting Kubernetes clean up the job.
		if !missing && ownedJob(j, b) && next.jobUID == string(j.GetUID()) {
			return c.armTTL(ctx, j)
		}
		return nil
	}
	if s.phase == "" {
		spec, err := decodeSpec(b, c.cfg.GitHost)
		if err != nil {
			return finish(s.fail("InvalidSpec", err.Error()))
		}
		if c.cfg.PrivateGitURL != "" && spec.GitURL != c.cfg.PrivateGitURL {
			return finish(s.fail("InvalidSpec", "Git repository is not approved for this private build namespace"))
		}
		if !missing {
			return finish(s.fail("JobCollision", "unexpected existing Job; create a new Build"))
		}
		// Claim the one attempt via resourceVersion before creating anything.
		// On an ambiguous create or crash, never silently start it again.
		s = state{phase: "Starting", reason: "CreatingJob", repository: outputRepository(c.cfg, spec), jobName: jobName(b)}
		job, err := renderJob(c.cfg, b, spec)
		if err != nil {
			return err
		}
		b, err = c.setStatus(ctx, b, s)
		if err != nil {
			return err
		}
		if b.GetDeletionTimestamp() != nil {
			return nil
		}
		j, err = c.resource(jobGVR).Create(ctx, job, metav1.CreateOptions{})
		if err != nil {
			return err
		}
		missing = false
	}
	if missing {
		return finish(s.fail("JobLost", "Job missing after build started; create a new Build to retry"))
	}
	if !ownedJob(j, b) || j.GetUID() == "" || (s.jobUID != "" && s.jobUID != string(j.GetUID())) {
		return finish(s.fail("JobCollision", "Job identity does not match this Build"))
	}
	s.jobUID = string(j.GetUID())
	if j.GetDeletionTimestamp() != nil {
		return finish(s.fail("JobDeleting", "Job was deleted before a result was recorded"))
	}
	complete, failed := jobTerminal(j)
	switch {
	case failed:
		return finish(s.fail("JobFailed", "build Job failed; inspect its logs"))
	case complete:
		digest, err := c.result(ctx, j)
		if err != nil {
			return err
		}
		if digest == "" {
			return finish(s.fail("ResultUnavailable", "completed Job did not provide one valid image digest"))
		}
		s.phase, s.reason, s.message, s.image = "Succeeded", "ImagePublished", "image digest published", s.repository+"@"+digest
		return finish(s)
	default:
		s.phase, s.reason, s.message = "Running", "JobActive", "waiting for build Job"
		_, err := c.setStatus(ctx, b, s)
		return err
	}
}

// Only a successful Pod controlled by this exact Job may supply the digest.
func (c *Controller) result(ctx context.Context, j *unstructured.Unstructured) (string, error) {
	pods, err := c.resource(podGVR).List(ctx, metav1.ListOptions{LabelSelector: labels.Set{"batch.kubernetes.io/controller-uid": string(j.GetUID())}.AsSelector().String()})
	if err != nil {
		return "", err
	}
	count := 0
	digest := ""
	for i := range pods.Items {
		p := &pods.Items[i]
		ref := metav1.GetControllerOf(p)
		phase, _, _ := unstructured.NestedString(p.Object, "status", "phase")
		if ref == nil || ref.APIVersion != "batch/v1" || ref.Kind != "Job" || ref.Name != j.GetName() || ref.UID != j.GetUID() || phase != "Succeeded" {
			continue
		}
		count++
		statuses, _, _ := unstructured.NestedSlice(p.Object, "status", "containerStatuses")
		for _, raw := range statuses {
			container, ok := raw.(map[string]any)
			if !ok || container["name"] != runnerName {
				continue
			}
			exit, found, _ := unstructured.NestedInt64(container, "state", "terminated", "exitCode")
			msg, _, _ := unstructured.NestedString(container, "state", "terminated", "message")
			msg = strings.TrimSpace(msg)
			if found && exit == 0 && digestPattern.MatchString(msg) {
				digest = msg
			}
		}
	}
	if count != 1 {
		return "", nil
	}
	return digest, nil
}

func (c *Controller) armTTL(ctx context.Context, j *unstructured.Unstructured) error {
	complete, failed := jobTerminal(j)
	_, exists, _ := unstructured.NestedInt64(j.Object, "spec", "ttlSecondsAfterFinished")
	if (!complete && !failed) || exists || j.GetDeletionTimestamp() != nil {
		return nil
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": j.GetResourceVersion()}, "spec": map[string]any{"ttlSecondsAfterFinished": jobTTL}})
	if err != nil {
		return err
	}
	_, err = c.resource(jobGVR).Patch(ctx, j.GetName(), types.MergePatchType, patch, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

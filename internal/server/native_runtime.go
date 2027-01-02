package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
)

const nativeSourceAnnotation = "luncur.dev/migration-source"

var (
	nativeMigrateTimeout       = 3 * time.Minute
	nativeMigratePollInterval  = 2 * time.Second
	nativeAutoMigrateInterval  = time.Minute
	nativeMigrateRetryInterval = 5 * time.Minute
)

func nativeKindSupported(kind string) bool {
	switch kind {
	case "", "web", "worker", "cron":
		return true
	}
	return false
}

func (s *server) ensureNativeController(namespace string) {
	if s.kube == nil {
		return
	}
	s.nativeMu.Lock()
	if s.nativeControllers == nil {
		s.nativeControllers = map[string]bool{}
	}
	if s.nativeControllers[namespace] {
		s.nativeMu.Unlock()
		return
	}
	s.nativeControllers[namespace] = true
	ctx := s.nativeCtx
	s.nativeMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		err := s.superviseNative(ctx, namespace)
		if err != nil && ctx.Err() == nil {
			log.Printf("native supervisor %s: %v", namespace, err)
			s.nativeMu.Lock()
			delete(s.nativeControllers, namespace)
			s.nativeMu.Unlock()
		}
	}()
}

// StartNativeRuntime installs the Application CRD when needed, starts the
// in-process namespace controllers, and migrates live legacy workloads.
func (s *server) StartNativeRuntime(ctx context.Context) {
	if s.kube == nil {
		return
	}
	s.nativeMu.Lock()
	s.nativeCtx = ctx
	s.nativeMu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err := s.ensureNativeCRD(cctx)
	cancel()
	if err != nil {
		log.Printf("native runtime: ensure CRD: %v", err)
		return
	}
	log.Printf("native runtime: enabled")
	if s.st != nil {
		if projects, err := s.st.ListProjects(); err == nil {
			for _, p := range projects {
				if envs, err := s.st.ListEnvironments(p.ID); err == nil {
					for _, env := range envs {
						s.ensureNativeController(env.Namespace)
					}
				}
			}
		}
	}
	s.autoMigrateLegacyApps(ctx)
	go s.autoMigrateLoop(ctx)
}

func (s *server) autoMigrateLoop(ctx context.Context) {
	runPeriodic(ctx, nativeAutoMigrateInterval, s.autoMigrateLegacyApps)
}

func runPeriodic(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fn(ctx)
		}
	}
}

func (s *server) nativeTargetFor(ctx context.Context, env store.Environment, a store.App) (namespace, name string, migrated bool, err error) {
	namespace, name = env.Namespace, a.Name
	targets, err := s.runtimeTargets(ctx)
	if err != nil {
		return "", "", false, err
	}
	if st, ok := targets[env.Namespace+"/"+a.Name]; ok {
		namespace, name = st.Namespace, st.Name
		migrated = namespace != env.Namespace || name != a.Name
	}
	return namespace, name, migrated, nil
}

type nativePrepare struct {
	spec    native.Spec
	support []render.Object
	routes  []render.Object
}

func prepareNativeApp(p store.Project, env store.Environment, a store.App, rendered render.Rendered, deployStamp string) (nativePrepare, error) {
	var out nativePrepare
	var dep *appsv1.Deployment
	var cj *batchv1.CronJob
	var svc *corev1.Service
	var hpa *autoscalingv2.HorizontalPodAutoscaler
	for _, object := range rendered.Objects {
		switch object.Kind {
		case "Deployment":
			dep = &appsv1.Deployment{}
			if err := json.Unmarshal(object.JSON, dep); err != nil {
				return out, err
			}
		case "CronJob":
			cj = &batchv1.CronJob{}
			if err := json.Unmarshal(object.JSON, cj); err != nil {
				return out, err
			}
		case "Service":
			svc = &corev1.Service{}
			if err := json.Unmarshal(object.JSON, svc); err != nil {
				return out, err
			}
		case "HorizontalPodAutoscaler":
			hpa = &autoscalingv2.HorizontalPodAutoscaler{}
			if err := json.Unmarshal(object.JSON, hpa); err != nil {
				return out, err
			}
		case "Secret", "ConfigMap", "PersistentVolumeClaim", "Gateway", "HTTPRoute", "Ingress":
			if object.Kind == "Gateway" || object.Kind == "HTTPRoute" || object.Kind == "Ingress" {
				out.routes = append(out.routes, object)
			} else {
				out.support = append(out.support, object)
			}
		case "PodDisruptionBudget":
		default:
			return out, fmt.Errorf("native runtime cannot represent rendered %s", object.Kind)
		}
	}
	_ = p
	kind := a.Kind
	if kind == "" {
		kind = "web"
	}
	var pod corev1.PodTemplateSpec
	var replicas int32 = 1
	if kind == "cron" {
		if cj == nil {
			return out, fmt.Errorf("cron app did not render a CronJob")
		}
		pod = cj.Spec.JobTemplate.Spec.Template
		suspend := a.Suspended
		if cj.Spec.Suspend != nil {
			suspend = *cj.Spec.Suspend
		}
		out.spec.Kind = "cron"
		out.spec.Cron = &native.CronSpec{Schedule: cj.Spec.Schedule, Suspended: suspend}
		if cj.Spec.TimeZone != nil {
			out.spec.Cron.TimeZone = *cj.Spec.TimeZone
		}
		if cj.Spec.StartingDeadlineSeconds != nil {
			out.spec.Cron.StartingDeadlineSeconds = *cj.Spec.StartingDeadlineSeconds
		}
		replicas = 1
	} else {
		if dep == nil {
			return out, fmt.Errorf("app did not render a Deployment")
		}
		pod = dep.Spec.Template
		out.spec.Kind = kind
		if dep.Spec.Replicas != nil {
			replicas = *dep.Spec.Replicas
		} else if a.Replicas > 0 {
			replicas = int32(a.Replicas)
		}
	}
	if len(pod.Spec.Containers) != 1 {
		return out, fmt.Errorf("native runtime requires exactly one container")
	}
	container := pod.Spec.Containers[0]
	out.spec.Image = container.Image
	out.spec.DeployStamp = deployStamp
	out.spec.SecurityProfile = "baseline"
	if out.spec.Kind == "web" {
		out.spec.HealthPath = a.HealthPath
		if a.Port > 0 {
			out.spec.Port = int32(a.Port)
		}
	}
	if out.spec.Kind == "web" {
		if svc != nil && len(svc.Spec.Ports) > 0 {
			out.spec.ServicePort = svc.Spec.Ports[0].Port
		} else {
			out.spec.ServicePort = 80
		}
	}
	if hpa != nil && hpa.Spec.MinReplicas != nil && hpa.Spec.MaxReplicas > 0 && len(hpa.Spec.Metrics) == 1 {
		m := hpa.Spec.Metrics[0]
		if m.Resource != nil && m.Resource.Target.AverageUtilization != nil {
			min := int32(*hpa.Spec.MinReplicas)
			out.spec.Scaling = &native.Scaling{
				MinReplicas: min,
				MaxReplicas: hpa.Spec.MaxReplicas,
				TargetCPU:   *m.Resource.Target.AverageUtilization,
			}
		}
	}
	if out.spec.Scaling == nil {
		r := replicas
		out.spec.Replicas = &r
	}
	if container.Resources.Requests != nil {
		req := map[string]string{}
		for name, q := range container.Resources.Requests {
			switch name {
			case corev1.ResourceCPU, corev1.ResourceMemory:
				req[string(name)] = q.String()
			}
		}
		if len(req) > 0 {
			out.spec.Resources.Requests = req
		}
	}
	if container.Resources.Limits != nil {
		lim := map[string]string{}
		for name, q := range container.Resources.Limits {
			switch name {
			case corev1.ResourceCPU, corev1.ResourceMemory:
				lim[string(name)] = q.String()
			}
		}
		if len(lim) > 0 {
			out.spec.Resources.Limits = lim
		}
	}
	out.spec.GPUCount = int32(a.GPUCount)
	out.spec.Spread = len(pod.Spec.TopologySpreadConstraints) > 0
	for _, ref := range container.EnvFrom {
		if ref.SecretRef != nil {
			out.spec.SecretRefs = append(out.spec.SecretRefs, ref.SecretRef.Name)
		}
		if ref.ConfigMapRef != nil {
			out.spec.ConfigMapRefs = append(out.spec.ConfigMapRefs, ref.ConfigMapRef.Name)
		}
	}
	for _, ref := range pod.Spec.ImagePullSecrets {
		out.spec.ImagePullSecrets = append(out.spec.ImagePullSecrets, ref.Name)
	}
	if lifecycle := container.Lifecycle; lifecycle != nil && lifecycle.PreStop != nil && lifecycle.PreStop.Sleep != nil {
		secs := lifecycle.PreStop.Sleep.Seconds
		if secs > 25 {
			secs = 25
		}
		out.spec.PreStopSleep = int32(secs)
	}
	claims := map[string]string{}
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim != nil {
			claims[v.Name] = v.PersistentVolumeClaim.ClaimName
		}
	}
	for _, m := range container.VolumeMounts {
		claim, ok := claims[m.Name]
		if !ok {
			return out, fmt.Errorf("native runtime only supports PVC-backed volumes (mount %s)", m.Name)
		}
		out.spec.VolumeMounts = append(out.spec.VolumeMounts, native.VolumeMount{
			Name: m.Name, ClaimName: claim, MountPath: m.MountPath, ReadOnly: m.ReadOnly,
		})
	}
	return out, nil
}

func nativeSpecMap(spec native.Spec) (map[string]any, error) {
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&spec)
	if err != nil {
		return nil, err
	}
	// omitempty cannot distinguish an omitted list from an explicitly empty
	// list. Keep nil as omission (preserve GitOps-owned values) and encode
	// non-nil empty slices as requests to clear the field.
	keep := func(key string, values []string) {
		if values == nil {
			return
		}
		out := make([]any, 0, len(values))
		for _, v := range values {
			out = append(out, v)
		}
		raw[key] = out
	}
	keep("configMapRefs", spec.ConfigMapRefs)
	keep("secretRefs", spec.SecretRefs)
	keep("imagePullSecrets", spec.ImagePullSecrets)
	if spec.VolumeMounts != nil {
		mounts := make([]any, 0, len(spec.VolumeMounts))
		for _, m := range spec.VolumeMounts {
			mounts = append(mounts, map[string]any{"name": m.Name, "claimName": m.ClaimName, "mountPath": m.MountPath, "readOnly": m.ReadOnly})
		}
		raw["volumeMounts"] = mounts
	}
	return raw, nil
}

func (s *server) upsertNativeApplication(ctx context.Context, namespace string, a store.App, spec native.Spec) (*unstructured.Unstructured, error) {
	return s.upsertNativeApplicationWithSource(ctx, namespace, a.Name, namespace+"/"+a.Name, spec)
}

func (s *server) upsertNativeApplicationNamed(ctx context.Context, namespace, name string, spec native.Spec) (*unstructured.Unstructured, error) {
	return s.upsertNativeApplicationWithSource(ctx, namespace, name, namespace+"/"+name, spec)
}

func (s *server) upsertNativeApplicationWithSource(ctx context.Context, namespace, name, source string, spec native.Spec) (*unstructured.Unstructured, error) {
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return nil, fmt.Errorf("dynamic kubernetes client unavailable")
	}
	specMap, err := nativeSpecMap(spec)
	if err != nil {
		return nil, err
	}
	r := dyn.Resource(native.ApplicationGVR).Namespace(namespace)
	for attempt := 0; attempt < 5; attempt++ {
		existing, err := r.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			obj := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": native.APIVersion, "kind": native.Kind,
				"metadata": map[string]any{
					"name": name, "namespace": namespace,
					"labels": map[string]any{
						"app.kubernetes.io/managed-by": "luncur",
						"app.kubernetes.io/name":       name,
						"luncur.dev/runtime":           "native",
					},
					"annotations": map[string]any{
						nativeSourceAnnotation: source,
						"luncur.dev/runtime":   "native",
					},
				},
				"spec": specMap,
			}}
			created, err := r.Create(ctx, obj, metav1.CreateOptions{FieldManager: "luncur"})
			if apierrors.IsAlreadyExists(err) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("create native Application %s/%s: %w", namespace, name, err)
			}
			return created, nil
		}
		if err != nil {
			return nil, err
		}
		an := existing.GetAnnotations()
		if owner := an[nativeSourceAnnotation]; owner != source {
			return nil, fmt.Errorf("application %s/%s identity is missing or belongs to another source", namespace, name)
		}
		manager := existing.GetLabels()["app.kubernetes.io/managed-by"]
		if manager != "luncur" && manager != "luncur-native-migration" {
			return nil, fmt.Errorf("application %s/%s has an unrecognized manager", namespace, name)
		}
		// Field-specific optimistic update: only fields present in the new
		// desired spec are changed. Omitted fields stay with their existing
		// owner (GitOps, another controller or a previous render).
		updateSpec := map[string]any{}
		if existingSpec, _, _ := unstructured.NestedMap(existing.Object, "spec"); existingSpec != nil {
			if _, ok := existingSpec["releaseRef"]; ok {
				return nil, fmt.Errorf("application %s/%s uses a protected release; publish a new release instead", namespace, name)
			}
			for k, v := range existingSpec {
				updateSpec[k] = v
			}
		}
		delete(updateSpec, "releaseRef")
		for k, v := range specMap {
			updateSpec[k] = v
		}
		updated := existing.DeepCopy()
		labels := updated.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels["app.kubernetes.io/managed-by"] = "luncur"
		labels["app.kubernetes.io/name"] = name
		labels["luncur.dev/runtime"] = "native"
		updated.SetLabels(labels)
		if an == nil {
			an = map[string]string{}
		}
		an[nativeSourceAnnotation] = source
		an["luncur.dev/runtime"] = "native"
		updated.SetAnnotations(an)
		updated.Object["spec"] = updateSpec
		out, err := r.Update(ctx, updated, metav1.UpdateOptions{FieldManager: "luncur"})
		if apierrors.IsConflict(err) {
			return nil, apierrors.NewConflict(native.ApplicationGVR.GroupResource(), name, err)
		}
		if err != nil {
			return nil, fmt.Errorf("update native Application %s/%s: %w", namespace, name, err)
		}
		return out, nil
	}
	return nil, fmt.Errorf("update native Application %s/%s: too many conflicts", namespace, name)
}

func nativeAliasService(a store.App, namespace, uid string, port int32) (render.Object, error) {
	if port <= 0 {
		port = 80
	}
	target := a.Port
	if target <= 0 {
		target = 8080
	}
	obj := map[string]any{
		"apiVersion": "v1", "kind": "Service",
		"metadata": map[string]any{
			"name": a.Name, "namespace": namespace,
			"labels": map[string]any{
				"app.kubernetes.io/name":       a.Name,
				"app.kubernetes.io/managed-by": "luncur",
				"luncur.dev/runtime":           "native",
			},
		},
		"spec": map[string]any{
			"type":     "ClusterIP",
			"selector": map[string]any{"luncur.dev/application-uid": uid},
			"ports":    []any{map[string]any{"name": "http", "port": int64(port), "targetPort": int64(target), "protocol": "TCP"}},
		},
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return render.Object{}, err
	}
	return render.Object{Kind: "Service", JSON: raw}, nil
}

func renameNamespace(objects []render.Object, namespace string) ([]render.Object, error) {
	out := make([]render.Object, 0, len(objects))
	for _, object := range objects {
		var raw map[string]any
		if err := json.Unmarshal(object.JSON, &raw); err != nil {
			return nil, err
		}
		meta, _ := raw["metadata"].(map[string]any)
		if meta == nil {
			meta = map[string]any{}
		}
		meta["namespace"] = namespace
		raw["metadata"] = meta
		updated, err := json.Marshal(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, render.Object{Kind: object.Kind, JSON: updated})
	}
	return out, nil
}

func (s *server) applyNativeAlias(ctx context.Context, namespace string, a store.App, uid string, port int32) error {
	if port <= 0 {
		port = 80
	}
	svc, err := nativeAliasService(a, namespace, uid, port)
	if err != nil {
		return err
	}
	return s.kube.Apply(ctx, namespace, []render.Object{svc})
}

func (s *server) applyNativeSupport(ctx context.Context, namespace string, objects []render.Object) error {
	if len(objects) > 0 {
		if err := s.kube.Apply(ctx, namespace, objects); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) applyNativeRoutes(ctx context.Context, env store.Environment, res nativePrepare) error {
	if len(res.routes) > 0 {
		if err := s.applyGatewayObjects(ctx, env.Namespace, res.routes); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) applyNativeApp(ctx context.Context, p store.Project, env store.Environment, a store.App, d store.Deployment, image string) error {
	rendered, err := s.renderApp(p, env, a, image, true)
	if err != nil {
		return err
	}
	res, err := prepareNativeApp(p, env, a, rendered, d.ID)
	if err != nil {
		return err
	}
	targetNS, targetName, migrated, err := s.nativeTargetFor(ctx, env, a)
	if err != nil {
		return err
	}
	if !migrated {
		if err := s.ensureEnvNamespace(ctx, env); err != nil {
			return err
		}
		s.ensureNativeController(targetNS)
	}
	support := res.support
	if targetNS != env.Namespace {
		kept := make([]render.Object, 0, len(support))
		for _, object := range support {
			if object.Kind == "Secret" || object.Kind == "ConfigMap" {
				kept = append(kept, object)
			}
		}
		support, err = renameNamespace(kept, targetNS)
		if err != nil {
			return err
		}
	}
	if err := s.applyNativeSupport(ctx, targetNS, support); err != nil {
		return err
	}
	app, err := s.upsertNativeApplicationWithSource(ctx, targetNS, targetName, env.Namespace+"/"+a.Name, res.spec)
	if err != nil {
		return err
	}
	if migrated {
		return nil
	}
	legacyActive := false
	if cs, _ := s.kube.Clients(); cs != nil {
		if dep, err := cs.AppsV1().Deployments(targetNS).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
			replicas := int32(1)
			if dep.Spec.Replicas != nil {
				replicas = *dep.Spec.Replicas
			}
			legacyActive = replicas > 0
		}
	}
	if res.spec.Kind == "web" && !legacyActive {
		if err := s.applyNativeAlias(ctx, targetNS, a, string(app.GetUID()), res.spec.ServicePort); err != nil {
			return err
		}
	}
	if err := s.applyNativeRoutes(ctx, env, res); err != nil {
		return err
	}
	if legacyActive {
		uid, port := string(app.GetUID()), res.spec.ServicePort
		go func() {
			bg, cancel := context.WithTimeout(context.Background(), nativeMigrateTimeout)
			defer cancel()
			if err := s.waitNativeReady(bg, targetNS, a.Name); err != nil {
				log.Printf("native runtime %s/%s: waiting to retire legacy: %v", targetNS, a.Name, err)
				return
			}
			if res.spec.Kind == "web" {
				if err := s.applyNativeAlias(bg, targetNS, a, uid, port); err != nil {
					log.Printf("native runtime %s/%s: switch Service: %v", targetNS, a.Name, err)
					return
				}
			}
			_ = s.retireLegacyWorkload(bg, env, a)
		}()
	}
	return nil
}

func (s *server) nativeApplication(ctx context.Context, namespace, name string) (*unstructured.Unstructured, error) {
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return nil, fmt.Errorf("dynamic kubernetes client unavailable")
	}
	return dyn.Resource(native.ApplicationGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
}

type nativeAppState struct {
	phase                string
	uid                  string
	generation, observed int64
	desired, available   int64
	reason, message      string
	exists               bool
}

func (s *server) nativeApplicationState(ctx context.Context, namespace, name string) (nativeAppState, error) {
	obj, err := s.nativeApplication(ctx, namespace, name)
	if apierrors.IsNotFound(err) {
		return nativeAppState{}, nil
	}
	if err != nil {
		return nativeAppState{}, err
	}
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	gen := obj.GetGeneration()
	observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
	desired, _, _ := unstructured.NestedInt64(obj.Object, "status", "desiredReplicas")
	available, _, _ := unstructured.NestedInt64(obj.Object, "status", "availableReplicas")
	reason, message := "", ""
	if items, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions"); len(items) > 0 {
		if c, ok := items[0].(map[string]any); ok {
			reason, _ = c["reason"].(string)
			message, _ = c["message"].(string)
		}
	}
	return nativeAppState{phase: phase, uid: string(obj.GetUID()), generation: gen, observed: observed, desired: desired, available: available, reason: reason, message: message, exists: true}, nil
}

func (s *server) deleteNativeApplication(ctx context.Context, namespace, name string) error {
	if s.kube == nil {
		return nil
	}
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return nil
	}
	r := dyn.Resource(native.ApplicationGVR).Namespace(namespace)
	obj, err := r.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) || obj == nil {
		return nil
	}
	if err != nil {
		return err
	}
	id := identityOf(obj)
	opts, err := id.deleteOptions()
	if err != nil {
		return err
	}
	err = r.Delete(ctx, name, opts)
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (s *server) deleteNativeApplicationIfUID(ctx context.Context, namespace, name, expectedUID string) error {
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return fmt.Errorf("dynamic kubernetes client unavailable")
	}
	if expectedUID == "" {
		return fmt.Errorf("refusing to delete native Application without identity")
	}
	r := dyn.Resource(native.ApplicationGVR).Namespace(namespace)
	obj, err := r.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(obj.GetUID()) != expectedUID {
		return fmt.Errorf("native Application identity changed; refusing deletion")
	}
	uid := obj.GetUID()
	rv := obj.GetResourceVersion()
	policy := metav1.DeletePropagationForeground
	err = r.Delete(ctx, name, metav1.DeleteOptions{
		Preconditions:     &metav1.Preconditions{UID: &uid, ResourceVersion: &rv},
		PropagationPolicy: &policy,
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (s *server) waitNativeReady(ctx context.Context, namespace, name string) error {
	deadline := time.Now().Add(nativeMigrateTimeout)
	for {
		st, err := s.nativeApplicationState(ctx, namespace, name)
		if err != nil {
			return err
		}
		if st.exists && st.observed >= st.generation {
			switch st.phase {
			case "Ready", "Suspended":
				if st.phase == "Suspended" || st.desired == 0 || st.available >= st.desired {
					return nil
				}
			case "Failed":
				return fmt.Errorf("native Application %s/%s failed: %s %s", namespace, name, st.reason, st.message)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for native Application %s/%s", namespace, name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(nativeMigratePollInterval):
		}
	}
}

func (s *server) autoMigrateLegacyApps(ctx context.Context) {
	if s.st == nil || s.kube == nil {
		return
	}
	statuses, err := s.runtimeTargets(ctx)
	if err != nil {
		log.Printf("native migrate: target lookup unavailable: %v", err)
		return
	}
	sources := map[string]bool{}
	for source := range statuses {
		sources[source] = true
	}
	projects, err := s.st.ListProjects()
	if err != nil {
		log.Printf("native migrate: list projects: %v", err)
		return
	}
	for _, p := range projects {
		if ctx.Err() != nil {
			return
		}
		envs, err := s.st.ListEnvironments(p.ID)
		if err != nil {
			continue
		}
		for _, env := range envs {
			apps, err := s.st.ListAppsInEnv(env.ID)
			if err != nil {
				continue
			}
			for _, a := range apps {
				if a.Ejected || !nativeKindSupported(a.Kind) {
					continue
				}
				source := env.Namespace + "/" + a.Name
				if sources[source] {
					// Existing mappings, including manual staging or deactivated
					// Applications, are never retired by the sweep. Only a
					// verified cutover in migrateLegacyAppToNative may remove
					// source objects.
					continue
				}
				d, ok := s.liveDeploymentFor(a)
				if !ok {
					continue
				}
				if s.nativeMigrateBackoff(source) {
					continue
				}
				if err := s.migrateLegacyAppToNative(ctx, p, env, a, d); err != nil {
					s.recordNativeMigrateFailure(source)
					log.Printf("native migrate %s: %v", source, err)
					continue
				}
				s.clearNativeMigrateFailure(source)
				sources[source] = true
				log.Printf("native migrate %s: migrated", source)
			}
		}
	}
}

func (s *server) nativeMigrateBackoff(source string) bool {
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	last, ok := s.nativeMigrateAttempts[source]
	if !ok {
		return false
	}
	interval := nativeMigrateRetryInterval
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	return time.Since(last) < interval
}

func (s *server) recordNativeMigrateFailure(source string) {
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	if s.nativeMigrateAttempts == nil {
		s.nativeMigrateAttempts = map[string]time.Time{}
	}
	s.nativeMigrateAttempts[source] = time.Now()
}

func (s *server) clearNativeMigrateFailure(source string) {
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	delete(s.nativeMigrateAttempts, source)
}

func (s *server) liveDeploymentFor(a store.App) (store.Deployment, bool) {
	d, err := s.st.LatestDeployment(a.ID)
	if err == nil && d.Status == "live" {
		return d, true
	}
	if err == nil && d.Status == "failed" {
		if live, err := s.st.LatestLiveDeployment(a.ID); err == nil {
			return live, true
		}
	}
	return store.Deployment{}, false
}

func (s *server) migrateLegacyAppToNative(ctx context.Context, p store.Project, env store.Environment, a store.App, d store.Deployment) error {
	cs, _ := s.kube.Clients()
	if cs == nil {
		return fmt.Errorf("typed kubernetes client unavailable")
	}
	rendered, err := s.renderApp(p, env, a, d.ImageRef, true)
	if err != nil {
		return err
	}
	res, err := prepareNativeApp(p, env, a, rendered, d.ID)
	if err != nil {
		return err
	}
	hasDeployment := false
	var originalReplicas int32 = 1
	var sourceUID string
	if dep, err := cs.AppsV1().Deployments(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
		hasDeployment = true
		sourceUID = string(dep.UID)
		if dep.Spec.Replicas != nil {
			originalReplicas = *dep.Spec.Replicas
		}
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	var originalCronSuspend bool
	hasCron := false
	cronUID := ""
	if res.spec.Kind == "cron" {
		if cj, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
			hasCron = true
			cronUID = string(cj.UID)
			originalCronSuspend = cj.Spec.Suspend != nil && *cj.Spec.Suspend
		} else if !apierrors.IsNotFound(err) {
			return err
		}
	}
	if !hasDeployment && !hasCron {
		return nil
	}
	if err := s.ensureEnvNamespace(ctx, env); err != nil {
		return err
	}
	s.ensureNativeController(env.Namespace)

	aliasBefore, err := captureAliasService(ctx, s, env.Namespace, a.Name)
	if err != nil {
		return err
	}
	stopLegacyFirst := res.spec.Kind == "cron" || len(res.spec.VolumeMounts) > 0
	restoreLegacy := func() error {
		if hasDeployment {
			dep, err := cs.AppsV1().Deployments(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			if string(dep.UID) != sourceUID {
				return fmt.Errorf("legacy Deployment identity changed; intervention required")
			}
			r := originalReplicas
			dep.Spec.Replicas = &r
			if _, err := cs.AppsV1().Deployments(env.Namespace).Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
				return err
			}
		}
		if hasCron {
			cj, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			if string(cj.UID) != cronUID {
				return fmt.Errorf("legacy CronJob identity changed; intervention required")
			}
			suspend := originalCronSuspend
			cj.Spec.Suspend = &suspend
			if _, err := cs.BatchV1().CronJobs(env.Namespace).Update(ctx, cj, metav1.UpdateOptions{}); err != nil {
				return err
			}
		}
		return nil
	}
	rollback := func(nativeUID string, needAlias bool, cause error) error {
		var errs []string
		if nativeUID != "" {
			if err := s.deleteNativeApplicationIfUID(ctx, env.Namespace, a.Name, nativeUID); err != nil {
				errs = append(errs, err.Error())
			}
		}
		if needAlias {
			if err := restoreAliasService(ctx, s, env.Namespace, a.Name, aliasBefore); err != nil {
				errs = append(errs, err.Error())
			}
		}
		if err := restoreLegacy(); err != nil {
			errs = append(errs, err.Error())
		}
		if len(errs) > 0 {
			return fmt.Errorf("%v; rollback intervention required: %s", cause, strings.Join(errs, "; "))
		}
		return cause
	}

	if stopLegacyFirst {
		if hasCron {
			cj, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			if string(cj.UID) != cronUID {
				return fmt.Errorf("legacy CronJob identity changed before cutover")
			}
			suspend := true
			cj.Spec.Suspend = &suspend
			if _, err := cs.BatchV1().CronJobs(env.Namespace).Update(ctx, cj, metav1.UpdateOptions{}); err != nil {
				return err
			}
		}
		if hasDeployment {
			if err := s.scaleLegacyDeployment(ctx, cs, env.Namespace, a.Name, 0); err != nil {
				return err
			}
			if len(res.spec.VolumeMounts) > 0 {
				if err := s.waitLegacyPodsGone(ctx, env.Namespace, a.Name); err != nil {
					return rollback("", false, err)
				}
			}
		}
	}

	if err := s.applyNativeSupport(ctx, env.Namespace, res.support); err != nil {
		return rollback("", false, err)
	}
	app, err := s.upsertNativeApplication(ctx, env.Namespace, a, res.spec)
	if err != nil {
		return rollback("", false, err)
	}
	nativeUID := string(app.GetUID())
	if err := s.waitNativeReady(ctx, env.Namespace, a.Name); err != nil {
		return rollback(nativeUID, false, err)
	}
	aliasChanged := false
	if res.spec.Kind == "web" {
		if err := s.applyNativeAlias(ctx, env.Namespace, a, nativeUID, res.spec.ServicePort); err != nil {
			return rollback(nativeUID, false, err)
		}
		aliasChanged = true
	}
	if err := s.applyNativeRoutes(ctx, env, res); err != nil {
		return rollback(nativeUID, aliasChanged, err)
	}
	_ = s.retireLegacyWorkload(ctx, env, a)
	return nil
}

func (s *server) scaleLegacyDeployment(ctx context.Context, cs kubernetes.Interface, namespace, name string, replicas int32) error {
	if cs == nil {
		return nil
	}
	dep, err := cs.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	r := replicas
	dep.Spec.Replicas = &r
	_, err = cs.AppsV1().Deployments(namespace).Update(ctx, dep, metav1.UpdateOptions{})
	return err
}

func (s *server) waitLegacyPodsGone(ctx context.Context, namespace, name string) error {
	cs, _ := s.kube.Clients()
	if cs == nil {
		return nil
	}
	deadline := time.Now().Add(nativeMigrateTimeout)
	for {
		pods, err := cs.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + name})
		if err != nil {
			return err
		}
		active := false
		for _, pod := range pods.Items {
			if pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
				active = true
				break
			}
		}
		if !active {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("legacy pods for %s/%s did not terminate", namespace, name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(nativeMigratePollInterval):
		}
	}
}

func (s *server) watchNativeRollout(p store.Project, env store.Environment, a store.App, d store.Deployment) {
	pol, err := s.st.GetAppPolicy(a.ID)
	if err != nil {
		pol = store.DefaultAppPolicy(a.ID)
	}
	timeout := time.Duration(pol.RolloutTimeout) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout+2*time.Minute)
	defer cancel()
	started := time.Now()
	targetNS, targetName, _, err := s.nativeTargetFor(ctx, env, a)
	if err != nil {
		s.gateFailed(ctx, p, env, a, d, "native target lookup unavailable: "+err.Error(), false)
		return
	}
	s.buildLogf(d, "rollout: waiting up to %s for native Application to become ready", timeout)
	for {
		if latest, err := s.st.LatestDeployment(a.ID); err == nil && latest.ID != d.ID {
			s.gateFailed(ctx, p, env, a, d, fmt.Sprintf("superseded by deploy #%d before it became ready", latest.Seq), false)
			return
		}
		st, err := s.nativeApplicationState(ctx, targetNS, targetName)
		switch {
		case err != nil:
			log.Printf("native rollout %s/%s #%d: %v", env.Namespace, a.Name, d.Seq, err)
		case !st.exists:
			s.gateFailed(ctx, p, env, a, d, "native Application was deleted during the rollout", false)
			return
		case st.observed >= st.generation:
			desired := int(st.desired)
			if desired == 0 {
				desired = a.Replicas
			}
			if err := s.st.SetDeployProgress(d.ID, int(st.available), desired); err != nil {
				log.Printf("native rollout: record progress: %v", err)
			}
			switch st.phase {
			case "Ready", "Suspended":
				if st.phase == "Suspended" || st.desired == 0 || st.available >= st.desired {
					if targetNS == env.Namespace && a.Kind != "cron" && a.Kind != "worker" {
						if obj, err := s.nativeApplication(ctx, targetNS, targetName); err == nil {
							port, _, _ := unstructured.NestedInt64(obj.Object, "spec", "servicePort")
							if port == 0 {
								port, _, _ = unstructured.NestedInt64(obj.Object, "spec", "port")
							}
							if port > 0 {
								if err := s.applyNativeAlias(ctx, targetNS, a, string(obj.GetUID()), int32(port)); err != nil {
									log.Printf("native runtime: switch Service %s/%s: %v", targetNS, a.Name, err)
								}
							}
						}
					}
					_ = s.retireLegacyWorkload(ctx, env, a)
					s.gateDone(ctx, p, env, a, d)
					return
				}
			case "Failed":
				reason := st.reason
				if reason == "" {
					reason = "native runtime rollout failed"
				}
				if st.message != "" {
					reason += ": " + st.message
				}
				s.gateFailed(ctx, p, env, a, d, reason, true)
				return
			}
		}
		if time.Since(started) > timeout {
			s.gateFailed(context.Background(), p, env, a, d, "rollout gate timed out", true)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(rolloutPoll):
		}
	}
}

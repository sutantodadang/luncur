package native

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func testApp() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{"apiVersion": APIVersion, "kind": Kind, "metadata": map[string]any{"name": "demo", "namespace": "test-apps", "uid": "app-uid", "generation": int64(1)}, "spec": map[string]any{"image": "nginxinc/nginx-unprivileged:1.28-alpine", "port": int64(8080), "replicas": int64(2)}}}
}
func testClient(objects ...runtime.Object) *fake.FakeDynamicClient {
	return fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{ApplicationGVR: "ApplicationList", ReleaseGVR: "ReleaseList", deploymentGVR: "DeploymentList", serviceGVR: "ServiceList", hpaGVR: "HorizontalPodAutoscalerList", cronGVR: "CronJobList", pdbGVR: "PodDisruptionBudgetList", routeGVR: "HTTPRouteList"}, objects...)
}
func testController(t *testing.T, client *fake.FakeDynamicClient, routes bool) *Controller {
	t.Helper()
	c, err := New(client, "test-apps", routes, 1)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func get(t *testing.T, c *Controller, gvr schema.GroupVersionResource, name string) *unstructured.Unstructured {
	t.Helper()
	o, err := c.resource(gvr).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestNativeRender(t *testing.T) {
	app := testApp()
	spec, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	dep := renderDeployment(app, spec)
	if !ownedBy(dep, app) {
		t.Fatal("missing controller owner")
	}
	if integer(dep.Object, "spec", "replicas") != 2 {
		t.Fatal("manual replicas not rendered")
	}
	token, _, _ := unstructured.NestedBool(dep.Object, "spec", "template", "spec", "automountServiceAccountToken")
	if token {
		t.Fatal("workload gets service account token")
	}
	if got := stringField(dep.Object, "spec", "template", "spec", "securityContext", "seccompProfile", "type"); got != "RuntimeDefault" {
		t.Fatalf("seccomp=%s", got)
	}
	spec.Scaling = &Scaling{MinReplicas: 2, MaxReplicas: 5, TargetCPU: 60}
	dep = renderDeployment(app, spec)
	if _, found, _ := unstructured.NestedFieldNoCopy(dep.Object, "spec", "replicas"); found {
		t.Fatal("operator would fight HPA")
	}
	if integer(renderHPA(app, spec).Object, "spec", "maxReplicas") != 5 {
		t.Fatal("incorrect autoscaler")
	}
	if got := stringField(renderService(app, spec).Object, "spec", "type"); got != "ClusterIP" {
		t.Fatal("service is not private by default")
	}
}

func TestNativeInvalidSpecs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*unstructured.Unstructured)
	}{
		{"missing port", func(a *unstructured.Unstructured) { unstructured.RemoveNestedField(a.Object, "spec", "port") }},
		{"invalid worker", func(a *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(a.Object, "worker", "spec", "kind")
		}},
		{"empty image", func(a *unstructured.Unstructured) { _ = unstructured.SetNestedField(a.Object, "", "spec", "image") }},
		{"external route disabled", func(a *unstructured.Unstructured) {
			_ = unstructured.SetNestedMap(a.Object, map[string]any{"gatewayName": "gateway", "hostnames": []any{"demo.example.com"}}, "spec", "route")
		}},
		{"scaling bounds", func(a *unstructured.Unstructured) {
			_ = unstructured.SetNestedMap(a.Object, map[string]any{"minReplicas": int64(3), "maxReplicas": int64(1), "targetCPU": int64(50)}, "spec", "scaling")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp()
			tc.mutate(app)
			client := testClient(app)
			c := testController(t, client, false)
			if err := c.reconcile(context.Background(), app.GetName()); err != nil {
				t.Fatal(err)
			}
			if got := stringField(get(t, c, ApplicationGVR, app.GetName()).Object, "status", "phase"); got != "Failed" {
				t.Fatalf("phase=%s", got)
			}
			if _, err := c.resource(deploymentGVR).Get(context.Background(), childName(app), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatalf("invalid app changed deployment: %v", err)
			}
		})
	}
}

func TestNativeReconcileCreatesOwnedResourcesAndResumes(t *testing.T) {
	ctx := context.Background()
	app := testApp()
	client := testClient(app)
	c := testController(t, client, false)
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	dep := get(t, c, deploymentGVR, childName(app))
	svc := get(t, c, serviceGVR, childName(app))
	if !ownedBy(dep, app) || !ownedBy(svc, app) {
		t.Fatal("expected owned resources")
	}
	if got := stringField(get(t, c, ApplicationGVR, app.GetName()).Object, "status", "phase"); got != "Progressing" {
		t.Fatalf("phase=%s", got)
	}
	// Simulate the actual Deployment controller completing the rollout.
	dep.SetGeneration(1)
	dep.Object["status"] = map[string]any{"observedGeneration": int64(1), "replicas": int64(2), "updatedReplicas": int64(2), "availableReplicas": int64(2)}
	if _, err := c.resource(deploymentGVR).Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Fake clients do not implement full apiserver SSA semantics. Pass through
	// the current resource for identical desired apply; actual SSA is covered by
	// the cluster E2E test.
	client.PrependReactor("patch", "*", func(action ktesting.Action) (bool, runtime.Object, error) {
		a := action.(ktesting.PatchAction)
		obj, err := client.Tracker().Get(a.GetResource(), a.GetNamespace(), a.GetName())
		return true, obj, err
	})
	fresh := testController(t, client, false)
	if err := fresh.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	if got := stringField(get(t, fresh, ApplicationGVR, app.GetName()).Object, "status", "phase"); got != "Ready" {
		t.Fatalf("restarted controller phase=%s", got)
	}
	client.ClearActions()
	if err := fresh.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "update" && action.GetSubresource() == "status" {
			t.Fatal("unchanged status rewritten")
		}
		if action.GetVerb() == "patch" {
			t.Fatal("unchanged desired state patched")
		}
	}
}

func TestNativeOwnershipCollision(t *testing.T) {
	ctx := context.Background()
	app := testApp()
	s, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	dep := renderDeployment(app, s)
	dep.SetOwnerReferences(nil)
	client := testClient(app, dep)
	c := testController(t, client, false)
	if err := c.reconcile(ctx, app.GetName()); err == nil {
		t.Fatal("foreign deployment adopted")
	}
	for _, a := range client.Actions() {
		if a.GetResource() == deploymentGVR && a.GetVerb() != "get" {
			t.Fatalf("foreign deployment changed: %v", a)
		}
	}
	if got := stringField(get(t, c, ApplicationGVR, app.GetName()).Object, "status", "phase"); got != "Failed" {
		t.Fatal(got)
	}
	svc := renderService(app, s)
	svc.SetOwnerReferences(nil)
	if _, err := c.resource(serviceGVR).Create(ctx, svc, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := c.remove(ctx, serviceGVR, app); err != nil {
		t.Fatal(err)
	}
	_ = get(t, c, serviceGVR, childName(app)) // foreign service retained
}

func TestNativeRemoveChecksOwnershipAndPreconditions(t *testing.T) {
	ctx := context.Background()
	app := testApp()
	s, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	svc := renderService(app, s)
	svc.SetUID("service-uid")
	svc.SetResourceVersion("42")
	client := testClient(app, svc)
	c := testController(t, client, false)
	if err := c.remove(ctx, serviceGVR, app); !errors.Is(err, errRemovalPending) {
		t.Fatalf("remove=%v", err)
	}
	for _, a := range client.Actions() {
		if del, ok := a.(ktesting.DeleteAction); ok {
			p := del.GetDeleteOptions().Preconditions
			if p == nil || p.UID == nil || *p.UID != "service-uid" || p.ResourceVersion == nil || *p.ResourceVersion != "42" {
				t.Fatal("unsafe delete")
			}
			return
		}
	}
	t.Fatal("missing delete")
}

func TestNativeInformerRecreatesDeletedChild(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := testApp()
	client := testClient(app)
	c := testController(t, client, false)
	// SSA pass-through for live fake object; no real API defaulting or managed fields.
	client.PrependReactor("patch", "*", func(action ktesting.Action) (bool, runtime.Object, error) {
		a := action.(ktesting.PatchAction)
		obj, err := client.Tracker().Get(a.GetResource(), a.GetNamespace(), a.GetName())
		return true, obj, err
	})
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := c.resource(serviceGVR).Get(ctx, childName(app), metav1.GetOptions{}); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("service not reconciled from watch")
	}
	wait()
	if err := c.resource(serviceGVR).Delete(ctx, childName(app), metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	wait()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("controller failed to stop")
	}
}

func TestNativeStatusRequiresCurrentGeneration(t *testing.T) {
	app := testApp()
	s, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	dep := renderDeployment(app, s)
	dep.SetGeneration(2)
	dep.Object["status"] = map[string]any{"observedGeneration": int64(1), "replicas": int64(2), "updatedReplicas": int64(2), "availableReplicas": int64(2)}
	if st := deploymentState(dep, s); st.phase != "Progressing" {
		t.Fatalf("stale status advertised %s", st.phase)
	}
	_ = unstructured.SetNestedField(dep.Object, int64(2), "status", "observedGeneration")
	if st := deploymentState(dep, s); st.phase != "Ready" {
		t.Fatalf("status=%s", st.phase)
	}
}

func TestNativeGatewayReadiness(t *testing.T) {
	app := testApp()
	_ = unstructured.SetNestedMap(app.Object, map[string]any{"gatewayName": "public", "gatewayNamespace": "gateway-system", "hostnames": []any{"app.example.com"}}, "spec", "route")
	spec, err := decodeSpec(app, true)
	if err != nil {
		t.Fatal(err)
	}
	route := renderRoute(app, spec)
	route.SetGeneration(2)
	if routeReady(route, spec.Route) {
		t.Fatal("missing Gateway status accepted")
	}
	status := map[string]any{"parents": []any{map[string]any{"parentRef": map[string]any{"name": "public", "namespace": "gateway-system"}, "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(1)}, map[string]any{"type": "ResolvedRefs", "status": "True", "observedGeneration": int64(1)}}}}}
	route.Object["status"] = status
	if routeReady(route, spec.Route) {
		t.Fatal("stale Gateway status accepted")
	}
	route.SetGeneration(1)
	if !routeReady(route, spec.Route) {
		t.Fatal("accepted and resolved route not ready")
	}
}

func TestNativeHashChecksLiveDrift(t *testing.T) {
	app := testApp()
	s, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	client := testClient(app)
	c := testController(t, client, false)
	ctx := context.Background()
	if _, err = c.apply(ctx, deploymentGVR, app, renderDeployment(app, s)); err != nil {
		t.Fatal(err)
	}
	dep := get(t, c, deploymentGVR, childName(app))
	_ = unstructured.SetNestedField(dep.Object, int64(8), "spec", "replicas")
	if _, err = c.resource(deploymentGVR).Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	patched := false
	client.PrependReactor("patch", "deployments", func(a ktesting.Action) (bool, runtime.Object, error) {
		patched = true
		desired := renderDeployment(app, s)
		return true, desired, nil
	})
	if _, err = c.apply(ctx, deploymentGVR, app, renderDeployment(app, s)); err != nil {
		t.Fatal(err)
	}
	if !patched {
		t.Fatal("hash ignored live replica drift")
	}
}

func TestNativeApplyMigratesOnlyOwnCreateManager(t *testing.T) {
	for _, tc := range []struct {
		name              string
		operation         metav1.ManagedFieldsOperationType
		migrationConflict bool
		applyConflict     bool
	}{
		{name: "create to apply", operation: metav1.ManagedFieldsOperationUpdate},
		{name: "already applied", operation: metav1.ManagedFieldsOperationApply},
		{name: "concurrent migration", operation: metav1.ManagedFieldsOperationUpdate, migrationConflict: true},
		{name: "foreign SSA conflict", operation: metav1.ManagedFieldsOperationUpdate, applyConflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			app := testApp()
			spec, err := decodeSpec(app, false)
			if err != nil {
				t.Fatal(err)
			}
			existing := renderDeployment(app, spec)
			existing.SetResourceVersion("42")
			own := metav1.ManagedFieldsEntry{
				Manager: manager, Operation: tc.operation, APIVersion: "apps/v1", FieldsType: "FieldsV1",
				FieldsV1: metav1.NewFieldsV1(`{"f:spec":{"f:replicas":{}}}`),
			}
			foreign := metav1.ManagedFieldsEntry{
				Manager: "another-controller", Operation: metav1.ManagedFieldsOperationApply, APIVersion: "apps/v1", FieldsType: "FieldsV1",
				FieldsV1: metav1.NewFieldsV1(`{"f:metadata":{"f:labels":{"f:external":{}}}}`),
			}
			status := metav1.ManagedFieldsEntry{
				Manager: manager, Operation: metav1.ManagedFieldsOperationUpdate, APIVersion: "apps/v1", FieldsType: "FieldsV1", Subresource: "status",
				FieldsV1: metav1.NewFieldsV1(`{"f:status":{"f:replicas":{}}}`),
			}
			existing.SetManagedFields([]metav1.ManagedFieldsEntry{own, foreign, status})
			client := testClient(app, existing)
			c := testController(t, client, false)
			replicas := int32(3)
			spec.Replicas = &replicas
			var patches []types.PatchType
			rv := "42"
			conflict := apierrors.NewConflict(deploymentGVR.GroupResource(), existing.GetName(), errors.New("concurrent field change"))
			client.PrependReactor("patch", "deployments", func(action ktesting.Action) (bool, runtime.Object, error) {
				a := action.(ktesting.PatchActionImpl)
				patches = append(patches, a.GetPatchType())
				if options := a.GetPatchOptions(); options.FieldManager != manager || options.Force != nil {
					t.Fatalf("unsafe patch options: %+v", options)
				}
				switch a.GetPatchType() {
				case types.JSONPatchType:
					var ops []struct {
						Op, Path string
						Value    json.RawMessage
					}
					if err := json.Unmarshal(a.GetPatch(), &ops); err != nil {
						t.Fatal(err)
					}
					if len(ops) != 2 || ops[0].Op != "replace" || ops[0].Path != "/metadata/managedFields" || ops[1].Op != "replace" || ops[1].Path != "/metadata/resourceVersion" || string(ops[1].Value) != `"42"` {
						t.Fatalf("migration lacks resourceVersion protection or modifies other fields: %s", a.GetPatch())
					}
					var fields []metav1.ManagedFieldsEntry
					if err := json.Unmarshal(ops[0].Value, &fields); err != nil {
						t.Fatal(err)
					}
					own.Operation = metav1.ManagedFieldsOperationApply
					if !reflect.DeepEqual(fields, []metav1.ManagedFieldsEntry{own, foreign, status}) {
						t.Fatalf("migration did not preserve manager ownership: %s", a.GetPatch())
					}
					if tc.migrationConflict {
						return true, nil, conflict
					}
					migrated := existing.DeepCopy()
					migrated.SetManagedFields(fields)
					rv = "43"
					migrated.SetResourceVersion(rv)
					return true, migrated, nil
				case types.ApplyPatchType:
					desired := &unstructured.Unstructured{}
					if err := json.Unmarshal(a.GetPatch(), desired); err != nil {
						t.Fatal(err)
					}
					if desired.GetResourceVersion() != rv || integer(desired.Object, "spec", "replicas") != 3 {
						t.Fatalf("apply has stale resourceVersion or wrong replicas: %s", a.GetPatch())
					}
					if tc.applyConflict {
						return true, nil, conflict
					}
					return true, desired, nil
				default:
					t.Fatalf("unexpected patch type: %s", a.GetPatchType())
					return true, nil, nil
				}
			})
			_, err = c.apply(ctx, deploymentGVR, app, renderDeployment(app, spec))
			if tc.migrationConflict || tc.applyConflict {
				if !apierrors.IsConflict(err) {
					t.Fatalf("expected conflict to propagate, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			want := []types.PatchType{types.ApplyPatchType}
			if tc.operation == metav1.ManagedFieldsOperationUpdate {
				want = []types.PatchType{types.JSONPatchType, types.ApplyPatchType}
			}
			if tc.migrationConflict {
				want = []types.PatchType{types.JSONPatchType}
			}
			if !reflect.DeepEqual(patches, want) {
				t.Fatalf("patch sequence = %v, want %v", patches, want)
			}
		})
	}
}

func TestNativeLegacyHealthAndServicePort(t *testing.T) {
	app := testApp()
	_ = unstructured.SetNestedField(app.Object, int64(80), "spec", "servicePort")
	_ = unstructured.SetNestedField(app.Object, "/health", "spec", "healthPath")
	_ = unstructured.SetNestedField(app.Object, int64(5), "spec", "preStopSleepSeconds")
	_ = unstructured.SetNestedField(app.Object, true, "spec", "spread")
	_ = unstructured.SetNestedMap(app.Object, map[string]any{"gatewayName": "public", "hostnames": []any{"demo.example.com"}}, "spec", "route")
	s, err := decodeSpec(app, true)
	if err != nil {
		t.Fatal(err)
	}
	dep := renderDeployment(app, s)
	containers, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "containers")
	c := containers[0].(map[string]any)
	for _, probe := range []string{"readinessProbe", "livenessProbe", "startupProbe"} {
		if stringField(c, probe, "httpGet", "path") != "/health" {
			t.Fatalf("missing %s", probe)
		}
	}
	if integer(c, "lifecycle", "preStop", "sleep", "seconds") != 5 {
		t.Fatal("preStop lost")
	}
	spread, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "topologySpreadConstraints")
	if len(spread) != 2 {
		t.Fatal("spread lost")
	}
	ports, _, _ := unstructured.NestedSlice(renderService(app, s).Object, "spec", "ports")
	if integer(ports[0].(map[string]any), "port") != 80 {
		t.Fatal("Service port lost")
	}
	rules, _, _ := unstructured.NestedSlice(renderRoute(app, s).Object, "spec", "rules")
	backends, _, _ := unstructured.NestedSlice(rules[0].(map[string]any), "backendRefs")
	if integer(backends[0].(map[string]any), "port") != 80 {
		t.Fatal("Gateway backend port lost")
	}
}

func TestNativeExistingPVC(t *testing.T) {
	app := testApp()
	_ = unstructured.SetNestedField(app.Object, int64(1), "spec", "replicas")
	_ = unstructured.SetNestedSlice(app.Object, []any{map[string]any{"name": "data", "claimName": "restored-data", "mountPath": "/data"}}, "spec", "volumeMounts")
	s, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	dep := renderDeployment(app, s)
	if stringField(dep.Object, "spec", "strategy", "type") != "Recreate" {
		t.Fatal("writable storage rolling update would overlap")
	}
	volumes, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "volumes")
	if len(volumes) != 1 || stringField(volumes[0].(map[string]any), "persistentVolumeClaim", "claimName") != "restored-data" {
		t.Fatal("PVC reference missing")
	}
	containers, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "containers")
	mounts, _, _ := unstructured.NestedSlice(containers[0].(map[string]any), "volumeMounts")
	if len(mounts) != 1 || stringField(mounts[0].(map[string]any), "mountPath") != "/data" {
		t.Fatal("PVC mount missing")
	}
	for _, tc := range []struct {
		name     string
		replicas int64
		hpa      bool
		mounts   []VolumeMount
	}{
		{"write scale", 2, false, s.VolumeMounts},
		{"write HPA", 0, true, s.VolumeMounts},
		{"root", 1, false, []VolumeMount{{Name: "a", ClaimName: "a", MountPath: "/"}}},
		{"reserved", 1, false, []VolumeMount{{Name: "a", ClaimName: "a", MountPath: "/proc/a"}}},
		{"overlap", 1, false, []VolumeMount{{Name: "a", ClaimName: "a", MountPath: "/data"}, {Name: "b", ClaimName: "b", MountPath: "/data/sub"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ValidateVolumeMounts(tc.mounts, tc.replicas, tc.hpa) == nil {
				t.Fatal("unsafe volume config accepted")
			}
		})
	}
	ro := []VolumeMount{{Name: "data", ClaimName: "existing", MountPath: "/data", ReadOnly: true}}
	if err = ValidateVolumeMounts(ro, 3, true); err != nil {
		t.Fatal(err)
	}
}

func TestNativeScheduledWorkload(t *testing.T) {
	app := testApp()
	_ = unstructured.SetNestedField(app.Object, "cron", "spec", "kind")
	unstructured.RemoveNestedField(app.Object, "spec", "port")
	_ = unstructured.SetNestedField(app.Object, int64(1), "spec", "replicas")
	_ = unstructured.SetNestedMap(app.Object, map[string]any{"schedule": "*/5 * * * *", "suspended": true, "timeZone": "Etc/UTC"}, "spec", "cron")
	s, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	job := renderCronJob(app, s)
	if !ownedBy(job, app) || job.GetKind() != "CronJob" || stringField(job.Object, "spec", "concurrencyPolicy") != "Forbid" || integer(job.Object, "spec", "startingDeadlineSeconds") != 60 {
		t.Fatalf("invalid CronJob: %+v", job.Object)
	}
	if got, _, _ := unstructured.NestedBool(job.Object, "spec", "suspend"); !got {
		t.Fatal("staged schedule ran")
	}
	if stringField(job.Object, "spec", "jobTemplate", "spec", "template", "spec", "restartPolicy") != "OnFailure" {
		t.Fatal("invalid Job restart policy")
	}
	client := testClient(app)
	controller := testController(t, client, false)
	if err = controller.reconcile(context.Background(), app.GetName()); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Resource(cronGVR).Namespace(app.GetNamespace()).Get(context.Background(), "native-"+app.GetName(), metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Resource(deploymentGVR).Namespace(app.GetNamespace()).Get(context.Background(), "native-"+app.GetName(), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("schedule created Deployment")
	}
	bad := app.DeepCopy()
	_ = unstructured.SetNestedField(bad.Object, "@hourly", "spec", "cron", "schedule")
	if _, err = decodeSpec(bad, false); err == nil {
		t.Fatal("invalid schedule accepted")
	}
}

func TestNativeDisruptionBudgetAndGPU(t *testing.T) {
	ctx := context.Background()
	app := testApp()
	_ = unstructured.SetNestedField(app.Object, int64(2), "spec", "gpuCount")
	client := testClient(app)
	c := testController(t, client, false)
	if err := c.reconcile(ctx, app.GetName()); err != nil {
		t.Fatal(err)
	}
	pdb := get(t, c, pdbGVR, childName(app))
	selector, _, _ := unstructured.NestedMap(pdb.Object, "spec", "selector", "matchLabels")
	if !ownedBy(pdb, app) || !reflect.DeepEqual(selector, labels(app)) || integer(pdb.Object, "spec", "maxUnavailable") != 1 {
		t.Fatal("invalid disruption protection")
	}
	dep := get(t, c, deploymentGVR, childName(app))
	pod, _, _ := unstructured.NestedMap(dep.Object, "spec", "template", "spec")
	res := pod["containers"].([]any)[0].(map[string]any)["resources"].(map[string]any)
	if pod["runtimeClassName"] != GPURuntimeClass || pod["nodeSelector"].(map[string]any)[GPUNodeLabel] != "true" ||
		res["requests"].(map[string]any)[GPUResource] != "2" || res["limits"].(map[string]any)[GPUResource] != "2" {
		t.Fatal("GPU workload does not pin resources and placement")
	}
	s, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	s.Scaling = &Scaling{MinReplicas: 1, MaxReplicas: 5, TargetCPU: 60}
	if disruptionBudgetRequired(s) {
		t.Fatal("PDB must follow autoscale floor")
	}
	s.Scaling.MinReplicas = 2
	if !disruptionBudgetRequired(s) {
		t.Fatal("multi-replica HPA missing PDB")
	}
	s.Kind = "cron"
	if disruptionBudgetRequired(s) {
		t.Fatal("cron must not have PDB")
	}
	s.Kind, s.Scaling = "web", nil
	one := int32(1)
	s.Replicas = &one
	if _, err := c.reconcileChildren(ctx, app, s); !errors.Is(err, errRemovalPending) {
		t.Fatalf("scale down must remove owned PDB first: %v", err)
	}
	if _, err := c.resource(pdbGVR).Get(ctx, childName(app), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("owned PDB retained after scale-down")
	}
	_ = unstructured.SetNestedField(app.Object, int64(MaxGPUCount+1), "spec", "gpuCount")
	if _, err := decodeSpec(app, false); err == nil {
		t.Fatal("unbounded GPU count accepted")
	}
}

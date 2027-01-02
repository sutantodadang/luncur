package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/secret"
	"github.com/sutantodadang/luncur/internal/store"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

type nativeTestFixture struct {
	s       *server
	st      *store.Store
	p       store.Project
	env     store.Environment
	app     store.App
	dyn     *dynamicfake.FakeDynamicClient
	cs      *k8sfake.Clientset
	patches map[string]string
}

func newNativeTestFixture(t *testing.T) *nativeTestFixture {
	t.Helper()
	st := newTestStore(t)
	p, err := st.CreateProject("native-shop")
	if err != nil {
		t.Fatal(err)
	}
	p, env := seedDefaultEnv(t, st, p)
	a, err := st.CreateAppInEnv(env.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	listKinds := map[schema.GroupVersionResource]string{
		native.ApplicationGVR: "ApplicationList",
		nativeCRDGVR:          "CustomResourceDefinitionList",
		{Group: "apps", Version: "v1", Resource: "deployments"}:                     "DeploymentList",
		{Group: "", Version: "v1", Resource: "services"}:                            "ServiceList",
		{Group: "", Version: "v1", Resource: "secrets"}:                             "SecretList",
		{Group: "", Version: "v1", Resource: "configmaps"}:                          "ConfigMapList",
		{Group: "", Version: "v1", Resource: "persistentvolumeclaims"}:              "PersistentVolumeClaimList",
		{Group: "", Version: "v1", Resource: "namespaces"}:                          "NamespaceList",
		{Group: "autoscaling", Version: "v2", Resource: "horizontalpodautoscalers"}: "HorizontalPodAutoscalerList",
		{Group: "policy", Version: "v1", Resource: "poddisruptionbudgets"}:          "PodDisruptionBudgetList",
		{Group: "batch", Version: "v1", Resource: "cronjobs"}:                       "CronJobList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}: "HTTPRouteList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}:   "GatewayList",
		{Group: "traefik.io", Version: "v1alpha1", Resource: "ingressroutes"}:       "IngressRouteList",
		{Group: "traefik.io", Version: "v1alpha1", Resource: "traefikservices"}:     "TraefikServiceList",
		{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}:             "PodMetricsList",
		{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}:          "IngressList",
		{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies"}:    "NetworkPolicyList",
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	raw, err := native.CRDJSON()
	if err != nil {
		t.Fatal(err)
	}
	var crdMap map[string]any
	if err := json.Unmarshal(raw, &crdMap); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(nativeCRDGVR).Create(t.Context(), &unstructured.Unstructured{Object: crdMap}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	rraw, err := native.ReleaseCRDJSON()
	if err != nil {
		t.Fatal(err)
	}
	var rcrdMap map[string]any
	if err := json.Unmarshal(rraw, &rcrdMap); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(nativeCRDGVR).Create(t.Context(), &unstructured.Unstructured{Object: rcrdMap}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f := &nativeTestFixture{st: st, p: p, env: env, app: a, dyn: dyn, patches: map[string]string{}}
	dyn.PrependReactor("patch", "*", func(a ktesting.Action) (bool, runtime.Object, error) {
		pa := a.(ktesting.PatchAction)
		f.patches[a.GetResource().Resource+"/"+pa.GetName()] = string(pa.GetPatch())
		return true, nil, nil
	})
	cs := k8sfake.NewSimpleClientset()
	f.cs = cs
	sealer, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	f.s = newServer(Deps{Store: st, Sealer: sealer, Kube: kube.NewForTest(dyn, cs), ExternalIP: "1.2.3.4"})
	f.s.nativeMu.Lock()
	f.s.nativeControllers = map[string]bool{env.Namespace: true}
	f.s.nativeMu.Unlock()
	return f
}

func TestApplyNativeCanaryTrackCreatesCanaryApplication(t *testing.T) {
	t.Parallel()
	f := newNativeTestFixture(t)
	d, err := f.st.CreateDeployment(f.app.ID, "deploying", "nginx:2", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.applyNativeCanaryTrack(t.Context(), f.p, f.env, f.app, d, "canary"); err != nil {
		t.Fatal(err)
	}
	obj, err := f.dyn.Resource(native.ApplicationGVR).Namespace(f.env.Namespace).Get(t.Context(), canaryName(f.app.Name), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec, _, _ := unstructured.NestedMap(obj.Object, "spec")
	if spec["image"] != "nginx:2" || spec["securityProfile"] != "baseline" || spec["deployStamp"] != d.ID+"-canary" {
		t.Fatalf("canary spec = %+v", spec)
	}
	if got, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas"); got != 1 {
		t.Fatalf("canary replicas = %v", got)
	}
	if _, found, _ := unstructured.NestedMap(obj.Object, "spec", "route"); found {
		t.Fatal("canary Application must not attach public route")
	}
	if _, found, _ := unstructured.NestedMap(obj.Object, "spec", "scaling"); found {
		t.Fatal("canary Application must not autoscale")
	}
	patch := f.patches["services/web-canary"]
	if !strings.Contains(patch, `"name":"web-canary"`) || !strings.Contains(patch, `"luncur.dev/application-uid"`) {
		t.Fatalf("canary Service patch = %s", patch)
	}
}

func TestPromoteNativeMainPreservesRouteAndUpdatesImage(t *testing.T) {
	t.Parallel()
	f := newNativeTestFixture(t)
	existing := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.Kind,
		"metadata": map[string]any{
			"name": "web", "namespace": f.env.Namespace, "uid": "main-uid",
			"labels":      map[string]any{"app.kubernetes.io/managed-by": "luncur"},
			"annotations": map[string]any{nativeSourceAnnotation: f.env.Namespace + "/web"},
		},
		"spec": map[string]any{
			"image": "nginx:1", "kind": "web", "port": int64(8080),
			"route": map[string]any{"gatewayName": "public", "hostnames": []any{"web.example.com"}},
		},
	}}
	if _, err := f.dyn.Resource(native.ApplicationGVR).Namespace(f.env.Namespace).Create(t.Context(), existing, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	d, err := f.st.CreateDeployment(f.app.ID, "deploying", "nginx:3", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.promoteNativeMain(t.Context(), f.p, f.env, f.app, d); err != nil {
		t.Fatal(err)
	}
	obj, err := f.dyn.Resource(native.ApplicationGVR).Namespace(f.env.Namespace).Get(t.Context(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := stringFieldTest(obj.Object, "spec", "image"); got != "nginx:3" {
		t.Fatalf("stable image = %q", got)
	}
	hosts, _, _ := unstructured.NestedStringSlice(obj.Object, "spec", "route", "hostnames")
	if len(hosts) != 1 || hosts[0] != "web.example.com" {
		t.Fatalf("route not preserved: %+v", obj.Object["spec"])
	}
	if obj.GetUID() != k8stypes.UID("main-uid") {
		t.Fatalf("uid changed: %s", obj.GetUID())
	}
}

func stringFieldTest(obj map[string]any, path ...string) string {
	v, _, _ := unstructured.NestedString(obj, path...)
	return v
}

func TestRetireLegacyWorkloadDeletesOldResources(t *testing.T) {
	t.Parallel()
	f := newNativeTestFixture(t)
	one := int32(1)
	_, err := f.cs.AppsV1().Deployments(f.env.Namespace).Create(t.Context(), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: f.env.Namespace, UID: "legacy-uid", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"}}, Spec: appsv1.DeploymentSpec{Replicas: &one}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.cs.AppsV1().Deployments(f.env.Namespace).Create(t.Context(), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web-canary", Namespace: f.env.Namespace, UID: "legacy-canary-uid", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur", "app.kubernetes.io/name": "web-canary", "luncur.dev/track": "canary"}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cs.BatchV1().CronJobs(f.env.Namespace).Create(t.Context(), &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: f.env.Namespace, UID: "legacy-uid", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cs.AutoscalingV2().HorizontalPodAutoscalers(f.env.Namespace).Create(t.Context(), &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: f.env.Namespace, UID: "legacy-uid", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cs.PolicyV1().PodDisruptionBudgets(f.env.Namespace).Create(t.Context(), &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: f.env.Namespace, UID: "legacy-uid", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "luncur"}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	seedEligibleNative(t, f)
	f.s.retireLegacyWorkload(t.Context(), f.env, f.app)
	for _, name := range []string{"web", "web-canary"} {
		if _, err := f.cs.AppsV1().Deployments(f.env.Namespace).Get(t.Context(), name, metav1.GetOptions{}); !kube.IsNotFound(err) {
			t.Fatalf("legacy Deployment %s still exists: %v", name, err)
		}
	}
	if _, err := f.cs.BatchV1().CronJobs(f.env.Namespace).Get(t.Context(), "web", metav1.GetOptions{}); !kube.IsNotFound(err) {
		t.Fatalf("legacy CronJob still exists: %v", err)
	}
	if _, err := f.cs.AutoscalingV2().HorizontalPodAutoscalers(f.env.Namespace).Get(t.Context(), "web", metav1.GetOptions{}); !kube.IsNotFound(err) {
		t.Fatalf("legacy HPA still exists: %v", err)
	}
	if _, err := f.cs.PolicyV1().PodDisruptionBudgets(f.env.Namespace).Get(t.Context(), "web", metav1.GetOptions{}); !kube.IsNotFound(err) {
		t.Fatalf("legacy PDB still exists: %v", err)
	}
}

func TestRunPeriodicRepeatsUntilCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ticks := make(chan struct{}, 8)
	go runPeriodic(ctx, 2*time.Millisecond, func(context.Context) {
		select {
		case ticks <- struct{}{}:
		default:
		}
	})
	for i := 0; i < 2; i++ {
		select {
		case <-ticks:
		case <-time.After(time.Second):
			t.Fatal("periodic callback did not run")
		}
	}
	cancel()
	time.Sleep(10 * time.Millisecond)
	select {
	case <-ticks:
		t.Fatal("periodic callback ran after cancellation")
	default:
	}
}

func TestNativeMigrateBackoff(t *testing.T) {
	t.Parallel()
	f := newNativeTestFixture(t)
	if f.s.nativeMigrateBackoff("luncur-a/web") {
		t.Fatal("fresh source should not be backed off")
	}
	f.s.recordNativeMigrateFailure("luncur-a/web")
	if !f.s.nativeMigrateBackoff("luncur-a/web") {
		t.Fatal("failed source should back off")
	}
	f.s.clearNativeMigrateFailure("luncur-a/web")
	if f.s.nativeMigrateBackoff("luncur-a/web") {
		t.Fatal("cleared source should retry")
	}
	old := nativeMigrateRetryInterval
	nativeMigrateRetryInterval = time.Millisecond
	t.Cleanup(func() { nativeMigrateRetryInterval = old })
	f.s.recordNativeMigrateFailure("luncur-a/web")
	time.Sleep(5 * time.Millisecond)
	if f.s.nativeMigrateBackoff("luncur-a/web") {
		t.Fatal("backoff should expire")
	}
}

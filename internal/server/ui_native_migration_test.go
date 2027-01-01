package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/nativemigration"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/secret"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestUINativeMigrationReadOnlyAdmin(t *testing.T) {
	t.Parallel()
	srv, st := settingsTestServer(t)
	admin, err := st.CreateUser("native-admin@example.com", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.CreateUser("native-member@example.com", "password123", "member")
	if err != nil {
		t.Fatal(err)
	}
	project, err := st.CreateProject("migration-fixture")
	if err != nil {
		t.Fatal(err)
	}
	app, err := st.CreateApp(project.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetEnv(app.ID, "PRIVATE_ENV_KEY", []byte("PRIVATE_ENV_VALUE")); err != nil {
		t.Fatal(err)
	}
	client := noRedirectClient()
	adminCookie := uiSessionCookie(t, st, admin.ID)
	memberCookie := uiSessionCookie(t, st, member.ID)
	const path = "/ui/settings/native-migration"
	for _, endpoint := range []string{path, path + "?format=json"} {
		status, _ := getUIPage(t, client, srv.URL, endpoint, memberCookie)
		if status != http.StatusNotFound {
			t.Fatalf("member %s: %d", endpoint, status)
		}
	}
	status, settings := getUIPage(t, client, srv.URL, "/ui/settings", adminCookie)
	if status != http.StatusOK || !strings.Contains(settings, path) {
		t.Fatal("settings missing migration link")
	}
	status, body := getUIPage(t, client, srv.URL, path, adminCookie)
	if status != http.StatusOK || !strings.Contains(body, "migration-fixture") || !strings.Contains(body, "migration not authorized") {
		t.Fatalf("migration page: %d %s", status, body)
	}
	if strings.Contains(body, "PRIVATE_ENV_") {
		t.Fatal("migration page exposed environment data")
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL+path+"?format=json", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(adminCookie)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("inventory download: %d %v", resp.StatusCode, resp.Header)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil || strings.Contains(string(raw), "PRIVATE_ENV_") {
		t.Fatal("inventory download exposed environment data or could not be read")
	}
	var report nativemigration.LegacyInventory
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Applications) != 1 || report.Applications[0].Name != "web" || report.Applications[0].EnvironmentVariables != 1 || len(report.Deployments) != 0 {
		t.Fatalf("unexpected inventory: %+v", report)
	}
	// The inventory has no mutation endpoint.
	req, err = http.NewRequest(http.MethodPost, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(adminCookie)
	post, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	post.Body.Close()
	if post.StatusCode != http.StatusMethodNotAllowed && post.StatusCode != http.StatusNotFound {
		t.Fatalf("migration mutation endpoint unexpectedly exists: %d", post.StatusCode)
	}
}

func TestUINativeMigrationPlanAndActionGuards(t *testing.T) {
	t.Parallel()
	st := newTestStore(t)
	sealer, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	source, target := "luncur-acme", "acme-native"
	raw, err := render.Render(render.Input{AppName: "web", Namespace: source, Image: "registry.example.com/web@sha256:" + strings.Repeat("a", 64), Host: "web.example.com", Port: 8080, Replicas: 1, CPUMilli: 100, MemoryMB: 128, HealthPath: "/health", PreStopSleep: 5, Security: "restricted"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var dep *appsv1.Deployment
	var svc *corev1.Service
	for _, obj := range raw.Objects {
		switch obj.Kind {
		case "Deployment":
			dep = &appsv1.Deployment{}
			if err = json.Unmarshal(obj.JSON, dep); err != nil {
				t.Fatal(err)
			}
		case "Service":
			svc = &corev1.Service{}
			if err = json.Unmarshal(obj.JSON, svc); err != nil {
				t.Fatal(err)
			}
		}
	}
	if dep == nil || svc == nil {
		t.Fatal("renderer did not produce Deployment and Service")
	}
	dep.UID, dep.Generation, dep.ResourceVersion = "deployment-uid", 1, "10"
	svc.UID, svc.ResourceVersion = "service-uid", "11"
	cs := kubefake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: source, UID: "source-ns-uid", ResourceVersion: "1"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: target, UID: "target-ns-uid", ResourceVersion: "2", Labels: map[string]string{"pod-security.kubernetes.io/enforce": "restricted"}}},
		dep, svc,
	)
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "luncur.dev", Version: "v1alpha1", Resource: "applications"}:        "ApplicationList",
		{Group: "luncur.dev", Version: "v1alpha1", Resource: "releases"}:            "ReleaseList",
		{Group: "apps", Version: "v1", Resource: "deployments"}:                     "DeploymentList",
		{Group: "", Version: "v1", Resource: "services"}:                            "ServiceList",
		{Group: "autoscaling", Version: "v2", Resource: "horizontalpodautoscalers"}: "HorizontalPodAutoscalerList",
		{Group: "policy", Version: "v1", Resource: "poddisruptionbudgets"}:          "PodDisruptionBudgetList",
		{Group: "batch", Version: "v1", Resource: "cronjobs"}:                       "CronJobList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}: "HTTPRouteList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}:   "GatewayList",
	})
	dataDir := t.TempDir()
	srv := newHTTPTest(t, Deps{Store: st, Sealer: sealer, Kube: kube.NewForTest(dyn, cs), DataDir: dataDir})
	admin, err := st.CreateUser("native-actions@example.com", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.CreateUser("native-actions-member@example.com", "password123", "member")
	if err != nil {
		t.Fatal(err)
	}
	client := noRedirectClient()
	csrf := uiCSRF(t, client, srv.URL)
	adminCookie := uiSessionCookie(t, st, admin.ID)
	memberCookie := uiSessionCookie(t, st, member.ID)
	actionURL := srv.URL + "/ui/settings/native-migration/action"
	form := url.Values{"action": {"plan"}, "source_namespace": {source}, "name": {"web"}, "target_namespace": {target}, "copy_config": {"1"}}
	resp := uiPost(t, client, actionURL, csrf, memberCookie, form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("member migration action: want 404, got %d", resp.StatusCode)
	}
	resp = uiPost(t, client, actionURL, csrf, adminCookie, form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/settings/native-migration" {
		t.Fatalf("plan action: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	planPath := filepath.Join(dataDir, migrationPlanDir, target+"__web.json")
	info, err := os.Stat(planPath)
	if err != nil || info.IsDir() {
		t.Fatalf("plan file not saved: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/ui/settings/native-migration/plans/"+target+"/web", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(adminCookie)
	dl, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer dl.Body.Close()
	if dl.StatusCode != http.StatusOK || !strings.Contains(dl.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("plan download: %d %v", dl.StatusCode, dl.Header)
	}
	var planned nativemigration.Plan
	if err := json.NewDecoder(dl.Body).Decode(&planned); err != nil || planned.ID == "" || planned.Request.TargetNamespace != target || len(planned.Blockers) != 0 {
		t.Fatalf("saved plan: %+v %v", planned, err)
	}
	status, body := getUIPage(t, client, srv.URL, "/ui/settings/native-migration", adminCookie)
	if status != http.StatusOK || !strings.Contains(body, "Saved review plans") || !strings.Contains(body, target+" / web") || !strings.Contains(body, planned.ID) {
		t.Fatalf("migration actions page missing saved plan: %d %s", status, body)
	}
	bad := url.Values{"action": {"activate"}, "target_namespace": {target}, "name": {"web"}, "plan_id": {"wrong"}}
	resp = uiPost(t, client, actionURL, csrf, adminCookie, bad)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "err=") {
		t.Fatalf("wrong plan id accepted: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	gwForm := url.Values{"action": {"create-gateway"}, "target_namespace": {target}, "gateway_name": {"public"}, "gateway_class": {"seimbang"}}
	resp = uiPost(t, client, actionURL, csrf, adminCookie, gwForm)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ui/settings/native-migration" {
		t.Fatalf("create gateway: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	gw, err := dyn.Resource(schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}).Namespace(target).Get(t.Context(), "public", metav1.GetOptions{})
	if err != nil || gw.GetName() != "public" {
		t.Fatalf("gateway not created: %v", err)
	}
}

func TestUIMigratedAppShowsNativeStatus(t *testing.T) {
	t.Parallel()
	st := newTestStore(t)
	sealer, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	project, err := st.CreateProject("migrated")
	if err != nil {
		t.Fatal(err)
	}
	project, env := seedDefaultEnv(t, st, project)
	if _, err := st.CreateAppInEnv(env.ID, "web", 8080, "web", ""); err != nil {
		t.Fatal(err)
	}
	appNS := env.Namespace
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "luncur.dev/v1alpha1", "kind": "Application",
		"metadata": map[string]any{
			"name": "web", "namespace": "migrated-native", "uid": "app-uid",
			"labels":      map[string]any{"app.kubernetes.io/managed-by": "luncur-native-migration"},
			"annotations": map[string]any{"luncur.dev/migration-plan": strings.Repeat("a", 64), "luncur.dev/migration-source": appNS + "/web", "luncur.dev/migration-staged": "false"},
		},
		"spec":   map[string]any{"kind": "web", "port": int64(8080), "replicas": int64(1)},
		"status": map[string]any{"phase": "Ready", "observedGeneration": int64(1), "desiredReplicas": int64(1), "availableReplicas": int64(1)},
	}}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "native-web-1", Namespace: "migrated-native", Labels: map[string]string{"luncur.dev/application-uid": "app-uid"}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Ready: true}}},
	}
	metrics := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "metrics.k8s.io/v1beta1", "kind": "PodMetrics",
		"metadata":   map[string]any{"name": "native-web-1", "namespace": "migrated-native", "labels": map[string]any{"luncur.dev/application-uid": "app-uid"}},
		"containers": []any{map[string]any{"name": "app", "usage": map[string]any{"cpu": "250m", "memory": "128Mi"}}},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "luncur.dev", Version: "v1alpha1", Resource: "applications"}: "ApplicationList",
		{Group: "luncur.dev", Version: "v1alpha1", Resource: "releases"}:     "ReleaseList",
		{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}:      "PodMetricsList",
	}, app)
	if _, err := dyn.Resource(schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}).Namespace("migrated-native").Create(t.Context(), metrics, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	srv := newHTTPTest(t, Deps{Store: st, Sealer: sealer, Kube: kube.NewForTest(dyn, kubefake.NewSimpleClientset(pod))})
	admin, err := st.CreateUser("native-view@example.com", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	client := noRedirectClient()
	ck := uiSessionCookie(t, st, admin.ID)
	status, projectPage := getUIPage(t, client, srv.URL, "/ui/projects/"+project.Name, ck)
	if status != http.StatusOK || !strings.Contains(projectPage, "native Ready") || !strings.Contains(projectPage, "migrated-native/web") {
		t.Fatalf("project page missing native status: %d %s", status, projectPage)
	}
	status, appPage := getUIPage(t, client, srv.URL, "/ui/projects/"+project.Name+"/apps/web", ck)
	if status != http.StatusOK || !strings.Contains(appPage, "Running in the native runtime") || !strings.Contains(appPage, "migrated-native/web") {
		t.Fatalf("app page missing native banner: %d %s", status, appPage)
	}
	status, observe := getUIPage(t, client, srv.URL, "/ui/projects/"+project.Name+"/apps/web?tab=observe", ck)
	if status != http.StatusOK || !strings.Contains(observe, "native-web-1") || !strings.Contains(observe, "250m") || !strings.Contains(observe, "128Mi") {
		t.Fatalf("observe page missing native pod resources: %d %s", status, observe)
	}
}

func TestNativeMigratedAppLogsResolve(t *testing.T) {
	t.Parallel()
	st := newTestStore(t)
	sealer, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	project, err := st.CreateProject("migrated")
	if err != nil {
		t.Fatal(err)
	}
	project, env := seedDefaultEnv(t, st, project)
	if _, err := st.CreateAppInEnv(env.ID, "api", 8080, "web", ""); err != nil {
		t.Fatal(err)
	}
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "luncur.dev/v1alpha1", "kind": "Application",
		"metadata": map[string]any{
			"name": "api", "namespace": "migrated-native", "uid": "api-uid",
			"labels":      map[string]any{"app.kubernetes.io/managed-by": "luncur-native-migration"},
			"annotations": map[string]any{"luncur.dev/migration-plan": strings.Repeat("a", 64), "luncur.dev/migration-source": env.Namespace + "/api", "luncur.dev/migration-staged": "false"},
		},
		"spec":   map[string]any{"kind": "web", "port": int64(8080), "replicas": int64(1)},
		"status": map[string]any{"phase": "Ready", "observedGeneration": int64(1)},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "luncur.dev", Version: "v1alpha1", Resource: "applications"}: "ApplicationList",
		{Group: "luncur.dev", Version: "v1alpha1", Resource: "releases"}:     "ReleaseList",
	}, app)
	legacyPod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "legacy-api-1", Namespace: env.Namespace, Labels: map[string]string{"app.kubernetes.io/name": "api"}}}
	nativePod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "native-api-1", Namespace: "migrated-native", Labels: map[string]string{"luncur.dev/application-uid": "api-uid"}}}
	srv := newHTTPTest(t, Deps{Store: st, Sealer: sealer, Kube: kube.NewForTest(dyn, kubefake.NewSimpleClientset(legacyPod, nativePod))})
	admin := seedUserToken(t, st, "logs@example.com", "admin")
	resp := doAuthed(t, "GET", srv.URL+"/v1/projects/"+project.Name+"/apps/api/logs", admin, "")
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("native logs: %d %v %s", resp.StatusCode, err, body)
	}
	if !strings.Contains(string(body), "data: [native-api-1] fake logs") || strings.Contains(string(body), "legacy-api-1") {
		t.Fatalf("logs did not resolve to native pod: %s", body)
	}
}

func TestResolveMigrationImageFromRunningPod(t *testing.T) {
	t.Parallel()
	digest := "sha256:" + strings.Repeat("a", 64)
	image := "registry.example.com/web@" + digest
	cs := kubefake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "luncur-acme"}, Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "registry.example.com/web:1"}}}}}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web-1", Namespace: "luncur-acme", Labels: map[string]string{"app.kubernetes.io/name": "web"}}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "app", ImageID: "docker-pullable://" + image}}}},
	)
	got, err := resolveMigrationImage(t.Context(), cs, nativemigration.Request{SourceNamespace: "luncur-acme", Name: "web"})
	if err != nil || got != image {
		t.Fatalf("resolve image: %q %v", got, err)
	}
	digestSource := "registry.example.com/web@" + digest
	cs2 := kubefake.NewSimpleClientset(&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "luncur-acme"}, Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: digestSource}}}}}})
	if got, err := resolveMigrationImage(t.Context(), cs2, nativemigration.Request{SourceNamespace: "luncur-acme", Name: "web"}); err != nil || got != "" {
		t.Fatalf("digest source should stay unchanged: %q %v", got, err)
	}
}

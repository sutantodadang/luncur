package server

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/secret"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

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
	status, settings := getUIPage(t, client, srv.URL, "/ui/settings", ck)
	if status != http.StatusOK || strings.Contains(settings, "native-migration") {
		t.Fatalf("settings still links native migration UI: %d", status)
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

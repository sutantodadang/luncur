package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativemigration"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func seedEligibleNative(t *testing.T, f *nativeTestFixture) {
	t.Helper()
	uid := "target-uid"
	spec := map[string]any{"kind": "web", "port": int64(8080), "replicas": int64(1), "image": "nginx:1"}
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.Kind, "spec": spec,
		"metadata": map[string]any{
			"name": f.app.Name, "namespace": f.env.Namespace, "uid": uid, "generation": int64(1),
			"labels":      map[string]any{"app.kubernetes.io/managed-by": "luncur"},
			"annotations": map[string]any{"luncur.dev/migration-source": f.env.Namespace + "/" + f.app.Name},
		},
		"status": map[string]any{"phase": "Ready", "observedGeneration": int64(1), "desiredReplicas": int64(1), "availableReplicas": int64(1)},
	}}
	if _, err := f.dyn.Resource(native.ApplicationGVR).Namespace(f.env.Namespace).Create(t.Context(), app, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cs.CoreV1().Services(f.env.Namespace).Create(t.Context(), &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: f.app.Name, Namespace: f.env.Namespace, UID: "svc-uid", ResourceVersion: "1"},
		Spec:       corev1.ServiceSpec{Selector: map[string]string{"luncur.dev/application-uid": uid}, Ports: []corev1.ServicePort{{Name: "http", Port: 80}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cs.CoreV1().Pods(f.env.Namespace).Create(t.Context(), &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "native-web-1", Namespace: f.env.Namespace, UID: "pod-uid", Labels: map[string]string{"luncur.dev/application-uid": uid}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cs.CoreV1().Endpoints(f.env.Namespace).Create(t.Context(), &corev1.Endpoints{ //nolint:staticcheck // legacy readiness fixture
		ObjectMeta: metav1.ObjectMeta{Name: f.app.Name, Namespace: f.env.Namespace},
		Subsets: []corev1.EndpointSubset{{ //nolint:staticcheck // legacy readiness fixture
			Addresses: []corev1.EndpointAddress{{IP: "10.0.0.1", TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: f.env.Namespace, Name: "native-web-1", UID: "pod-uid"}}},
			Ports:     []corev1.EndpointPort{{Port: 8080}},
		}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ing := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "Ingress",
		"metadata": map[string]any{"name": f.app.Name, "namespace": f.env.Namespace, "uid": "ingress-uid", "generation": int64(1)},
		"spec": map[string]any{"rules": []any{map[string]any{"host": "web.example.com", "http": map[string]any{"paths": []any{map[string]any{
			"path": "/", "pathType": "Prefix", "backend": map[string]any{"service": map[string]any{"name": f.app.Name, "port": map[string]any{"number": int64(80)}}},
		}}}}}},
	}}
	gvr := schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}
	if _, err := f.dyn.Resource(gvr).Namespace(f.env.Namespace).Create(t.Context(), ing, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestAuditStagedSourceSurvivesSweep(t *testing.T) {
	f := newNativeTestFixture(t)
	ctx := t.Context()
	deps := f.cs.AppsV1().Deployments(f.env.Namespace)
	src := f.env.Namespace + "/" + f.app.Name
	_, err := deps.Create(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
		Name: f.app.Name, Namespace: f.env.Namespace, UID: "original",
	}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := map[string]any{"kind": "web", "port": int64(8080), "replicas": int64(0), "image": "nginx:1"}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	a := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": "Application", "spec": spec,
		"metadata": map[string]any{
			"namespace": "trial-team", "name": f.app.Name, "uid": "target", "generation": int64(1),
			"labels": map[string]any{"app.kubernetes.io/managed-by": "luncur-native-migration"},
			"annotations": map[string]any{
				"luncur.dev/migration-source": src, "luncur.dev/migration-source-uid": "original",
				"luncur.dev/migration-plan": strings.Repeat("a", 64), "luncur.dev/migration-staged": "true",
				"luncur.dev/migration-staged-spec": fmt.Sprintf("%x", sha256.Sum256(raw)),
			},
		},
		"status": map[string]any{"phase": "Suspended", "observedGeneration": int64(1)},
	}}
	if _, err := f.dyn.Resource(native.ApplicationGVR).Namespace("trial-team").Create(ctx, a, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	st := f.s.nativeMigrationStatuses(ctx)[src]
	if !st.Staged || st.Phase != "Suspended" {
		t.Fatalf("invalid fixture: %+v", st)
	}
	f.s.autoMigrateLegacyApps(ctx)
	got, err := deps.Get(ctx, f.app.Name, metav1.GetOptions{})
	if err != nil || got.UID != "original" {
		t.Fatalf("source changed: %v", err)
	}
}

func TestNativeRetirementEligibility(t *testing.T) {
	base := nativemigration.Status{
		Namespace: "luncur-a", Name: "web", UID: "uid", Source: "luncur-a/web",
		Generation: 2, ObservedGeneration: 2, Replicas: 1, Phase: "Ready", Manager: "luncur",
	}
	if !retirementEligible(base) {
		t.Fatal("active owned ready status should be eligible")
	}
	cases := []struct {
		name string
		edit func(*nativemigration.Status)
	}{
		{"deactivated", func(s *nativemigration.Status) { s.Deactivated = true }},
		{"staged", func(s *nativemigration.Status) { s.Staged = true }},
		{"zero replicas", func(s *nativemigration.Status) { s.Replicas = 0; s.Phase = "Suspended" }},
		{"stale generation", func(s *nativemigration.Status) { s.ObservedGeneration = 1 }},
		{"terminating", func(s *nativemigration.Status) { s.Deleting = true }},
		{"unrecognized manager", func(s *nativemigration.Status) { s.Manager = "other" }},
		{"foreign source", func(s *nativemigration.Status) { s.Source = "luncur-b/web" }},
		{"scheduled suspended missing proof", func(s *nativemigration.Status) {
			s.Scheduled = true
			s.Phase = "Suspended"
			s.ScheduleSuspended = false
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := base
			tc.edit(&st)
			if retirementEligible(st) {
				t.Fatalf("status should be rejected: %+v", st)
			}
		})
	}
}

func TestNativeRetirementRejectsUnswitchedAlias(t *testing.T) {
	t.Parallel()
	f := newNativeTestFixture(t)
	seedEligibleNative(t, f)
	// Put the Service selector back to the legacy app label while the native
	// Application claims Ready: retirement must keep the source.
	svc, err := f.cs.CoreV1().Services(f.env.Namespace).Get(t.Context(), f.app.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	svc.Spec.Selector = map[string]string{"app.kubernetes.io/name": f.app.Name}
	if _, err := f.cs.CoreV1().Services(f.env.Namespace).Update(t.Context(), svc, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cs.AppsV1().Deployments(f.env.Namespace).Create(t.Context(), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: f.app.Name, Namespace: f.env.Namespace, UID: "original", ResourceVersion: "1"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f.s.retireLegacyWorkload(t.Context(), f.env, f.app)
	if _, err := f.cs.AppsV1().Deployments(f.env.Namespace).Get(t.Context(), f.app.Name, metav1.GetOptions{}); err != nil {
		t.Fatalf("source deleted before alias switch: %v", err)
	}
}

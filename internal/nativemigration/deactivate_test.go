package nativemigration

import (
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

func TestDeactivateAndVerifyDrained(t *testing.T) {
	s, req, p, st, dyn, ctx := routeFixture(t)
	apps := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace)
	app, err := apps.Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Deactivate(ctx, p, "wrong-uid", false); err == nil {
		t.Fatal("wrong UID accepted")
	}
	an := app.GetAnnotations()
	an[annotationRoute] = "recorded-route"
	app.SetAnnotations(an)
	if _, err = apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Deactivate(ctx, p, st.UID, false); err == nil {
		t.Fatal("route rollback prerequisite ignored")
	}
	delete(an, annotationRoute)
	app.SetAnnotations(an)
	if _, err = apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = unstructured.SetNestedField(app.Object, int64(3), "spec", "replicas"); err != nil {
		t.Fatal(err)
	}
	if _, err = apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Deactivate(ctx, p, st.UID, false); err == nil {
		t.Fatal("edited active target accepted")
	}
	if err = unstructured.SetNestedField(app.Object, int64(2), "spec", "replicas"); err != nil {
		t.Fatal(err)
	}
	if _, err = apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	proposed, err := s.Deactivate(ctx, p, st.UID, true)
	if err != nil || !proposed.DryRun || !proposed.Deactivated || proposed.Staged || proposed.Replicas != 0 || proposed.Drained {
		t.Fatalf("dry-run result: %+v %v", proposed, err)
	}
	current, err := s.Status(ctx, req.TargetNamespace, req.Name)
	if err != nil || current.Deactivated || current.Replicas != 2 {
		t.Fatalf("dry-run persisted: %+v %v", current, err)
	}
	result, err := s.Deactivate(ctx, p, st.UID, false)
	if err != nil || result.DryRun || !result.Deactivated || result.Replicas != 0 || result.Drained {
		t.Fatalf("deactivation: %+v %v", result, err)
	}
	result, err = s.Deactivate(ctx, p, st.UID, false)
	if err != nil || !result.Deactivated {
		t.Fatalf("idempotent deactivation: %+v %v", result, err)
	}
	if err = s.Rollback(ctx, req.TargetNamespace, req.Name, st.UID); err == nil {
		t.Fatal("deactivated target must not be abandonable")
	}
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil {
		t.Fatal("deactivated target must not be reactivated as untouched staging")
	}
	if _, err = s.VerifyDrained(ctx, p, st.UID); err == nil {
		t.Fatal("stale status accepted")
	}
	app, err = apps.Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = unstructured.SetNestedMap(app.Object, map[string]any{"observedGeneration": app.GetGeneration(), "phase": "Suspended"}, "status"); err != nil {
		t.Fatal(err)
	}
	if _, err = apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	ns, name := req.TargetNamespace, "native-"+req.Name
	zero := int32(0)
	controller := true
	owner := metav1.OwnerReference{APIVersion: native.APIVersion, Kind: native.Kind, Name: req.Name, UID: types.UID(st.UID), Controller: &controller}
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, UID: "dep-uid", Generation: 2, OwnerReferences: []metav1.OwnerReference{owner}}, Spec: appsv1.DeploymentSpec{Replicas: &zero, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"luncur.dev/application-uid": st.UID}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"luncur.dev/application-uid": st.UID}}}}, Status: appsv1.DeploymentStatus{ObservedGeneration: 2}}
	if _, err = s.Kube.AppsV1().Deployments(ns).Create(ctx, dep, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	hpa := &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "another-autoscaler"}, Spec: autoscalingv2.HorizontalPodAutoscalerSpec{ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{Name: name}}}
	if _, err = s.Kube.AutoscalingV2().HorizontalPodAutoscalers(ns).Create(ctx, hpa, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.VerifyDrained(ctx, p, st.UID); err == nil {
		t.Fatal("external HPA targeting native Deployment not detected")
	}
	if err = s.Kube.AutoscalingV2().HorizontalPodAutoscalers(ns).Delete(ctx, hpa.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	routes := dyn.Resource(schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}).Namespace(ns)
	route := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute", "metadata": map[string]any{"name": name, "namespace": ns}}}
	if _, err = routes.Create(ctx, route, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.VerifyDrained(ctx, p, st.UID); err == nil {
		t.Fatal("lingering HTTPRoute not detected")
	}
	if err = routes.Delete(ctx, name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	one := int32(1)
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "old-native-rs", Labels: map[string]string{"luncur.dev/application-uid": st.UID}}, Spec: appsv1.ReplicaSetSpec{Replicas: &one}}
	if _, err = s.Kube.AppsV1().ReplicaSets(ns).Create(ctx, rs, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.VerifyDrained(ctx, p, st.UID); err == nil {
		t.Fatal("active ReplicaSet not detected")
	}
	if err = s.Kube.AppsV1().ReplicaSets(ns).Delete(ctx, rs.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "terminating-native", Labels: map[string]string{"luncur.dev/application-uid": st.UID}}}
	if _, err = s.Kube.CoreV1().Pods(ns).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.VerifyDrained(ctx, p, st.UID); err == nil {
		t.Fatal("existing Pod accepted")
	}
	if err = s.Kube.CoreV1().Pods(ns).Delete(ctx, pod.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	drained, err := s.VerifyDrained(ctx, p, st.UID)
	if err != nil || !drained.Drained || !drained.Deactivated {
		t.Fatalf("drained: %+v %v", drained, err)
	}
	legacy, err := s.Kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil || *legacy.Spec.Replicas != 2 {
		t.Fatalf("legacy source modified: %v", err)
	}
}

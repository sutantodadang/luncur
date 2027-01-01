package nativetenant

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"
)

func dependencyFixture() (LegacyDependency, *corev1.Service, *unstructured.Unstructured, []runtime.Object) {
	req := LegacyDependency{Namespace: "team-native", Application: "web", ApplicationUID: "app-uid", LegacyNamespace: "luncur-legacy", Service: "addon-db", ServiceUID: "db-uid", Port: 5432}
	labels := map[string]string{"app.kubernetes.io/managed-by": "luncur", "luncur.dev/addon": "db"}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: req.LegacyNamespace, Name: req.Service, Labels: labels, UID: req.ServiceUID, ResourceVersion: "123"},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: corev1.ClusterIPNone, Selector: labels, Ports: []corev1.ServicePort{{Protocol: corev1.ProtocolTCP, Port: req.Port, TargetPort: intstr.FromInt32(req.Port)}}},
	}
	app := &unstructured.Unstructured{Object: map[string]any{"apiVersion": native.APIVersion, "kind": native.Kind, "metadata": map[string]any{"name": req.Application, "namespace": req.Namespace, "uid": string(req.ApplicationUID), "resourceVersion": "10"}}}
	namespaces := []runtime.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: req.Namespace, UID: "tenant-ns", Labels: map[string]string{"pod-security.kubernetes.io/enforce": "restricted"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: req.LegacyNamespace, UID: "legacy-ns"}},
	}
	return req, svc, app, namespaces
}

func TestLegacyDependencyExactEgressOnly(t *testing.T) {
	req, svc, app, namespaces := dependencyFixture()
	kube := kubefake.NewSimpleClientset(append(namespaces, svc)...)
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), app)
	data, err := RenderLegacyDependency(context.Background(), kube, dyn, req)
	if err != nil {
		t.Fatal(err)
	}
	var p networkingv1.NetworkPolicy
	if err = yaml.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	if p.Namespace != req.Namespace || !strings.HasPrefix(p.Name, "luncur-dep-") || p.Kind != "NetworkPolicy" ||
		len(p.OwnerReferences) != 1 || p.OwnerReferences[0].UID != req.ApplicationUID {
		t.Fatalf("unexpected policy identity: %+v", p.ObjectMeta)
	}
	if !reflect.DeepEqual(p.Spec.PodSelector.MatchLabels, map[string]string{"app.kubernetes.io/managed-by": "luncur-native", "luncur.dev/application-uid": string(req.ApplicationUID)}) ||
		len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != networkingv1.PolicyTypeEgress || len(p.Spec.Ingress) != 0 ||
		len(p.Spec.Egress) != 1 || len(p.Spec.Egress[0].To) != 1 || len(p.Spec.Egress[0].Ports) != 1 {
		t.Fatalf("unsafe egress policy: %+v", p.Spec)
	}
	peer := p.Spec.Egress[0].To[0]
	port := p.Spec.Egress[0].Ports[0]
	if peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != req.LegacyNamespace ||
		!reflect.DeepEqual(peer.PodSelector.MatchLabels, svc.Spec.Selector) || peer.IPBlock != nil ||
		port.Port.IntVal != req.Port || *port.Protocol != corev1.ProtocolTCP || port.EndPort != nil {
		t.Fatalf("dependency scope widened: %+v %+v", peer, port)
	}
	if p.Annotations["luncur.dev/dependency-service-uid"] != string(req.ServiceUID) ||
		p.Annotations["luncur.dev/dependency-service-resource-version"] != "123" {
		t.Fatal("missing reviewed identity")
	}
	for _, a := range append(kube.Actions(), dyn.Actions()...) {
		if a.GetVerb() != "get" || a.GetResource().Resource == "secrets" {
			t.Fatalf("renderer performed unexpected access: %+v", a)
		}
	}
	again, err := RenderLegacyDependency(context.Background(), kube, dyn, req)
	if err != nil || string(again) != string(data) {
		t.Fatal("non-deterministic render", err)
	}
}

func TestLegacyDependencyRejectsUnsafeServices(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*LegacyDependency, *corev1.Service, *unstructured.Unstructured)
	}{
		{"wrong app UID", func(r *LegacyDependency, _ *corev1.Service, _ *unstructured.Unstructured) { r.ApplicationUID = "other" }},
		{"wrong service UID", func(r *LegacyDependency, _ *corev1.Service, _ *unstructured.Unstructured) { r.ServiceUID = "other" }},
		{"same namespace", func(r *LegacyDependency, _ *corev1.Service, _ *unstructured.Unstructured) {
			r.LegacyNamespace = r.Namespace
		}},
		{"selectorless", func(_ *LegacyDependency, s *corev1.Service, _ *unstructured.Unstructured) { s.Spec.Selector = nil }},
		{"broad selector", func(_ *LegacyDependency, s *corev1.Service, _ *unstructured.Unstructured) {
			s.Spec.Selector = map[string]string{"app.kubernetes.io/managed-by": "luncur"}
		}},
		{"external name", func(_ *LegacyDependency, s *corev1.Service, _ *unstructured.Unstructured) {
			s.Spec.Type = corev1.ServiceTypeExternalName
		}},
		{"named port", func(_ *LegacyDependency, s *corev1.Service, _ *unstructured.Unstructured) {
			s.Spec.Ports[0].TargetPort = intstr.FromString("db")
		}},
		{"mapped port", func(_ *LegacyDependency, s *corev1.Service, _ *unstructured.Unstructured) {
			s.Spec.Ports[0].TargetPort = intstr.FromInt32(1234)
		}},
		{"wrong protocol", func(_ *LegacyDependency, s *corev1.Service, _ *unstructured.Unstructured) {
			s.Spec.Ports[0].Protocol = corev1.ProtocolUDP
		}},
		{"external IP", func(_ *LegacyDependency, s *corev1.Service, _ *unstructured.Unstructured) {
			s.Spec.ExternalIPs = []string{"192.0.2.1"}
		}},
		{"terminating app", func(_ *LegacyDependency, _ *corev1.Service, a *unstructured.Unstructured) {
			now := metav1.Now()
			a.SetDeletionTimestamp(&now)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, svc, app, namespaces := dependencyFixture()
			tc.edit(&req, svc, app)
			kube := kubefake.NewSimpleClientset(append(namespaces, svc)...)
			dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), app)
			if data, err := RenderLegacyDependency(context.Background(), kube, dyn, req); err == nil || len(data) != 0 {
				t.Fatalf("unsafe dependency accepted: %s", data)
			}
		})
	}
}

package nativetenant

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"

	"github.com/sutantodadang/luncur/internal/native"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// LegacyDependency describes an explicitly reviewed native Application and
// a retained legacy addon's headless Service. Returning YAML instead of
// applying permits administrators to review exactly which traffic is allowed.
type LegacyDependency struct {
	Namespace, Application   string
	ApplicationUID           types.UID
	LegacyNamespace, Service string
	ServiceUID               types.UID
	Port                     int32
}

func (r LegacyDependency) validate() error {
	if len(validation.IsDNS1123Label(r.Namespace)) != 0 || reservedTenantNamespace(r.Namespace) ||
		len(validation.IsDNS1123Label(r.LegacyNamespace)) != 0 || r.LegacyNamespace == r.Namespace ||
		(reservedTenantNamespace(r.LegacyNamespace) && r.LegacyNamespace != "luncur-apps") || len(validation.IsDNS1123Label(r.Application)) != 0 ||
		len(validation.IsDNS1123Label(r.Service)) != 0 || r.ApplicationUID == "" ||
		len(validation.IsValidLabelValue(string(r.ApplicationUID))) != 0 || r.ServiceUID == "" ||
		r.Port < 1 || r.Port > 65535 {
		return fmt.Errorf("explicit distinct tenant/legacy namespaces, Application and Service names/UIDs, and valid TCP port required")
	}
	return nil
}

// RenderLegacyDependency only reads live namespace, Application and Service
// metadata/specification. It never reads credentials, changes the legacy
// namespace, creates ingress policies, exposes an endpoint or writes an API
// object. Only standard legacy addon selectors and numeric headless ports
// are supported. Kubernetes NetworkPolicy selects Pods, not Service UIDs;
// administrators must re-review the policy after dependency replacement.
func RenderLegacyDependency(ctx context.Context, kube kubernetes.Interface, dyn dynamic.Interface, r LegacyDependency) ([]byte, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	targetNS, err := kube.CoreV1().Namespaces().Get(ctx, r.Namespace, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read target namespace: %w", err)
	}
	if targetNS.UID == "" || targetNS.DeletionTimestamp != nil || targetNS.Labels["pod-security.kubernetes.io/enforce"] != "restricted" ||
		targetNS.Labels["app.kubernetes.io/managed-by"] == "luncur" {
		return nil, fmt.Errorf("native target must be a live restricted non-legacy namespace")
	}
	legacyNS, err := kube.CoreV1().Namespaces().Get(ctx, r.LegacyNamespace, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read legacy namespace: %w", err)
	}
	if legacyNS.UID == "" || legacyNS.UID == targetNS.UID || legacyNS.DeletionTimestamp != nil {
		return nil, fmt.Errorf("legacy namespace must be live and distinct")
	}
	app, err := dyn.Resource(native.ApplicationGVR).Namespace(r.Namespace).Get(ctx, r.Application, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read native Application: %w", err)
	}
	if app.GetUID() != r.ApplicationUID || app.GetDeletionTimestamp() != nil || app.GetResourceVersion() == "" {
		return nil, fmt.Errorf("native Application identity changed or is terminating")
	}
	svc, err := kube.CoreV1().Services(r.LegacyNamespace).Get(ctx, r.Service, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read legacy addon Service: %w", err)
	}
	if svc.UID != r.ServiceUID || svc.DeletionTimestamp != nil || svc.ResourceVersion == "" {
		return nil, fmt.Errorf("legacy Service identity changed or is terminating")
	}
	addon := svc.Labels["luncur.dev/addon"]
	selector := map[string]string{"app.kubernetes.io/managed-by": "luncur", "luncur.dev/addon": addon}
	if addon == "" || len(validation.IsDNS1123Label(addon)) != 0 || svc.Name != "addon-"+addon ||
		svc.Labels["app.kubernetes.io/managed-by"] != "luncur" || !maps.Equal(svc.Spec.Selector, selector) ||
		svc.Spec.Type != corev1.ServiceTypeClusterIP || svc.Spec.ClusterIP != corev1.ClusterIPNone || svc.Spec.ExternalName != "" ||
		len(svc.Spec.ExternalIPs) != 0 {
		return nil, fmt.Errorf("dependency must be a standard legacy-managed headless addon Service with its exact Pod selector")
	}
	// A headless Service resolves directly to Pod IPs. Support only an
	// explicitly selected TCP port with no Service-to-Pod port translation.
	matches := 0
	for _, port := range svc.Spec.Ports {
		if port.Port != r.Port || port.Protocol != corev1.ProtocolTCP {
			continue
		}
		if port.TargetPort.Type != intstr.Int || port.TargetPort.IntVal != r.Port || port.NodePort != 0 {
			return nil, fmt.Errorf("legacy headless addon port must have an identical numeric TCP target port")
		}
		matches++
	}
	if matches != 1 {
		return nil, fmt.Errorf("reviewed TCP port not uniquely present on legacy addon Service")
	}
	// Revalidation protects review from name reuse/drift during inspection.
	latest, err := kube.CoreV1().Services(r.LegacyNamespace).Get(ctx, r.Service, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if latest.UID != svc.UID || latest.ResourceVersion != svc.ResourceVersion || latest.DeletionTimestamp != nil {
		return nil, fmt.Errorf("legacy Service changed during inspection; retry")
	}
	current, err := dyn.Resource(native.ApplicationGVR).Namespace(r.Namespace).Get(ctx, r.Application, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if current.GetUID() != app.GetUID() || current.GetDeletionTimestamp() != nil {
		return nil, fmt.Errorf("native Application changed during inspection; retry")
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%s/%d", targetNS.UID, app.GetUID(), svc.UID, r.Port)))
	name := fmt.Sprintf("luncur-dep-%x", sum[:12])
	port := intstr.FromInt32(r.Port)
	tcp := corev1.ProtocolTCP
	policy := &networkingv1.NetworkPolicy{
		TypeMeta: typeMeta("networking.k8s.io/v1", "NetworkPolicy"),
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: r.Namespace,
			Labels:          map[string]string{"app.kubernetes.io/managed-by": "luncur-native-migration"},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: native.APIVersion, Kind: native.Kind, Name: r.Application, UID: app.GetUID()}},
			Annotations: map[string]string{
				"luncur.dev/dependency-service":                  r.LegacyNamespace + "/" + svc.Name,
				"luncur.dev/dependency-service-uid":              string(svc.UID),
				"luncur.dev/dependency-service-resource-version": svc.ResourceVersion,
				"luncur.dev/dependency-namespace-uid":            string(legacyNS.UID),
				"luncur.dev/dependency-target-namespace-uid":     string(targetNS.UID),
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/managed-by": "luncur-native", "luncur.dev/application-uid": string(app.GetUID())}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": r.LegacyNamespace}},
					PodSelector:       &metav1.LabelSelector{MatchLabels: selector},
				}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}},
			}},
		},
	}
	return renderObjects([]runtime.Object{policy})
}

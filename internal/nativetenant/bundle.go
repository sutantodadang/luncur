// Package nativetenant renders an opt-in, namespace-scoped native runtime and
// tenant policy bundle. It performs no Kubernetes API calls or authorization.
package nativetenant

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"unicode"

	appsv1 "k8s.io/api/apps/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

// Config describes a new application tenant. The trusted operator namespace
// and cluster-wide CRDs must already exist; group bindings are opt-in.
type Config struct {
	Namespace, OperatorNamespace, Image                  string
	ViewerGroup, WriterGroup                             string
	DNSNamespace, DNSLabelKey, DNSLabelValue             string
	GPUQuota                                             int32
	Gateway                                              bool
	GatewayNamespace, GatewayLabelKey, GatewayLabelValue string
	GatewayPorts                                         []int32
	LocalImage                                           bool // Explicitly use only an image imported into each target node.
}

// DefaultConfig uses ordinary CoreDNS pod labels, which administrators must
// verify against their cluster's DNS implementation before applying.
func DefaultConfig() Config {
	return Config{
		OperatorNamespace: "luncur-native-system",
		DNSNamespace:      "kube-system",
		DNSLabelKey:       "k8s-app",
		DNSLabelValue:     "kube-dns",
	}
}

func (c Config) validate() error {
	if c.GPUQuota < 0 || c.GPUQuota > 1000 {
		return fmt.Errorf("GPU quota must be between 0 and 1000")
	}
	if len(validation.IsDNS1123Label(c.Namespace)) != 0 || len(c.Namespace) > 40 ||
		reservedTenantNamespace(c.Namespace) {
		return fmt.Errorf("tenant namespace must be a non-reserved DNS label of at most 40 characters")
	}
	if len(validation.IsDNS1123Label(c.OperatorNamespace)) != 0 || c.OperatorNamespace == c.Namespace ||
		c.OperatorNamespace == "default" || strings.HasPrefix(c.OperatorNamespace, "kube-") {
		return fmt.Errorf("operator namespace must be a separate, non-reserved trusted namespace")
	}
	if c.Image == "" || len(c.Image) > 512 || strings.IndexFunc(c.Image, invalidText) >= 0 {
		return fmt.Errorf("an explicit operator image without whitespace is required")
	}
	for _, group := range []string{c.ViewerGroup, c.WriterGroup} {
		if group != "" && (len(group) > 256 || strings.HasPrefix(group, "system:") || group == "*" || strings.IndexFunc(group, invalidText) >= 0) {
			return fmt.Errorf("team groups must be explicit, non-system Kubernetes group names without whitespace")
		}
	}
	if len(validation.IsDNS1123Label(c.DNSNamespace)) != 0 || c.DNSNamespace == c.Namespace ||
		len(validation.IsQualifiedName(c.DNSLabelKey)) != 0 || c.DNSLabelValue == "" ||
		len(validation.IsValidLabelValue(c.DNSLabelValue)) != 0 {
		return fmt.Errorf("DNS egress requires an explicit non-tenant namespace and non-empty pod label selector")
	}
	if c.Gateway {
		if len(validation.IsDNS1123Label(c.GatewayNamespace)) != 0 || c.GatewayNamespace == c.Namespace ||
			len(validation.IsQualifiedName(c.GatewayLabelKey)) != 0 || c.GatewayLabelValue == "" ||
			len(validation.IsValidLabelValue(c.GatewayLabelValue)) != 0 || len(c.GatewayPorts) == 0 || len(c.GatewayPorts) > 16 {
			return fmt.Errorf("gateway requires a separate infrastructure namespace, explicit pod label and 1–16 TCP backend ports")
		}
		for _, port := range c.GatewayPorts {
			if port < 1 || port > 65535 {
				return fmt.Errorf("gateway backend ports must be between 1 and 65535")
			}
		}
	} else if c.GatewayNamespace != "" || c.GatewayLabelKey != "" || c.GatewayLabelValue != "" || len(c.GatewayPorts) != 0 {
		return fmt.Errorf("gateway ingress parameters require --gateway")
	}
	return nil
}

func reservedTenantNamespace(name string) bool {
	switch name {
	case "default", "luncur-native-system", "luncur-identity", "luncur-builds", "luncur-apps", "luncur-system":
		return true
	}
	return strings.HasPrefix(name, "kube-")
}

func invalidText(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

const (
	viewerRole = "luncur-tenant-viewer"
	writerRole = "luncur-tenant-writer"
)

func typeMeta(api, kind string) metav1.TypeMeta {
	return metav1.TypeMeta{APIVersion: api, Kind: kind}
}

func meta(ns, name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: ns, Name: name}
}

func quantityList(values map[corev1.ResourceName]string) corev1.ResourceList {
	result := make(corev1.ResourceList, len(values))
	for k, v := range values {
		result[k] = resource.MustParse(v)
	}
	return result
}

func resources(cpu, memory string) corev1.ResourceList {
	return quantityList(map[corev1.ResourceName]string{corev1.ResourceCPU: cpu, corev1.ResourceMemory: memory})
}

func rule(group string, names, verbs []string) rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: []string{group}, Resources: names, Verbs: verbs}
}

func role(ns, name string, rules ...rbacv1.PolicyRule) *rbacv1.Role {
	return &rbacv1.Role{TypeMeta: typeMeta("rbac.authorization.k8s.io/v1", "Role"), ObjectMeta: meta(ns, name), Rules: rules}
}

func binding(ns, name, roleName string, subject rbacv1.Subject) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{TypeMeta: typeMeta("rbac.authorization.k8s.io/v1", "RoleBinding"), ObjectMeta: meta(ns, name),
		RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: roleName}, Subjects: []rbacv1.Subject{subject}}
}

func viewerRules() []rbacv1.PolicyRule {
	return []rbacv1.PolicyRule{
		rule("luncur.dev", []string{"applications", "releases"}, []string{"get", "list", "watch"}),
		rule("apps", []string{"deployments"}, []string{"get", "list", "watch"}),
	}
}

func operatorRules() []rbacv1.PolicyRule {
	return []rbacv1.PolicyRule{
		rule("luncur.dev", []string{"applications", "releases"}, []string{"get", "list", "watch"}),
		rule("luncur.dev", []string{"applications/status"}, []string{"update"}),
		rule("apps", []string{"deployments"}, []string{"get", "list", "watch", "create", "patch"}),
		rule("", []string{"services"}, []string{"get", "list", "watch", "create", "patch", "delete"}),
		rule("batch", []string{"cronjobs"}, []string{"get", "list", "watch", "create", "patch"}),
		rule("policy", []string{"poddisruptionbudgets"}, []string{"get", "list", "watch", "create", "patch", "delete"}),
		rule("autoscaling", []string{"horizontalpodautoscalers"}, []string{"get", "list", "watch", "create", "patch", "delete"}),
	}
}

func securityObjects(c Config) []runtime.Object {
	ns := c.Namespace
	namespace := &corev1.Namespace{TypeMeta: typeMeta("v1", "Namespace"), ObjectMeta: meta("", ns)}
	namespace.Labels = map[string]string{
		"pod-security.kubernetes.io/enforce": "restricted",
		"pod-security.kubernetes.io/audit":   "restricted",
		"pod-security.kubernetes.io/warn":    "restricted",
	}
	quota := &corev1.ResourceQuota{TypeMeta: typeMeta("v1", "ResourceQuota"), ObjectMeta: meta(ns, "luncur-tenant-budget"),
		Spec: corev1.ResourceQuotaSpec{Hard: quantityList(map[corev1.ResourceName]string{
			"count/applications.luncur.dev":              "25",
			"count/releases.luncur.dev":                  "200",
			"count/deployments.apps":                     "25",
			"count/replicasets.apps":                     "200",
			"count/horizontalpodautoscalers.autoscaling": "25",
			"count/poddisruptionbudgets.policy":          "25", "requests.nvidia.com/gpu": fmt.Sprint(c.GPUQuota),
			"count/cronjobs.batch": "25", "count/jobs.batch": "200",
			"services": "25", "services.loadbalancers": "0", "services.nodeports": "0",
			"pods": "50", "requests.cpu": "4", "requests.memory": "4Gi",
			"limits.cpu": "20", "limits.memory": "16Gi",
		})}}
	limits := &corev1.LimitRange{TypeMeta: typeMeta("v1", "LimitRange"), ObjectMeta: meta(ns, "luncur-tenant-defaults"),
		Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
			Type: corev1.LimitTypeContainer, DefaultRequest: resources("50m", "64Mi"),
			Default: resources("500m", "256Mi"), Max: resources("4", "4Gi"),
		}}}}
	deny := &networkingv1.NetworkPolicy{TypeMeta: typeMeta("networking.k8s.io/v1", "NetworkPolicy"), ObjectMeta: meta(ns, "luncur-deny-by-default"),
		Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}}}
	// An empty podSelector in a peer refers only to this policy's namespace.
	within := &networkingv1.NetworkPolicy{TypeMeta: deny.TypeMeta, ObjectMeta: meta(ns, "luncur-within-tenant"),
		Spec: networkingv1.NetworkPolicySpec{PolicyTypes: deny.Spec.PolicyTypes,
			Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}}},
			Egress:  []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}}}}}
	udp, tcp, port := corev1.ProtocolUDP, corev1.ProtocolTCP, intstr.FromInt32(53)
	dns := &networkingv1.NetworkPolicy{TypeMeta: deny.TypeMeta, ObjectMeta: meta(ns, "luncur-tenant-dns"),
		Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": c.DNSNamespace}},
					PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{c.DNSLabelKey: c.DNSLabelValue}},
				}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: &udp, Port: &port}, {Protocol: &tcp, Port: &port}},
			}}}}
	out := []runtime.Object{namespace, deny, within, dns, quota, limits}
	if c.Gateway {
		quota.Spec.Hard["count/httproutes.gateway.networking.k8s.io"] = resource.MustParse("25")
		ports := slices.Clone(c.GatewayPorts)
		slices.Sort(ports)
		tcpPorts := []networkingv1.NetworkPolicyPort{}
		for _, p := range slices.Compact(ports) {
			target := intstr.FromInt32(p)
			tcpPorts = append(tcpPorts, networkingv1.NetworkPolicyPort{Protocol: &tcp, Port: &target})
		}
		gateway := &networkingv1.NetworkPolicy{TypeMeta: deny.TypeMeta, ObjectMeta: meta(ns, "luncur-tenant-gateway"),
			Spec: networkingv1.NetworkPolicySpec{
				PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/managed-by": "luncur-native"}},
				PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
				Ingress: []networkingv1.NetworkPolicyIngressRule{{
					From: []networkingv1.NetworkPolicyPeer{{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": c.GatewayNamespace}},
						PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{c.GatewayLabelKey: c.GatewayLabelValue}},
					}},
					Ports: tcpPorts,
				}},
			}}
		out = append(out, gateway)
	}
	return out
}

func accessObjects(c Config) []runtime.Object {
	ns := c.Namespace
	writerRules := append(viewerRules(),
		rule("luncur.dev", []string{"applications"}, []string{"create", "patch", "update", "delete"}),
		rule("luncur.dev", []string{"releases"}, []string{"create", "delete"}))
	out := []runtime.Object{role(ns, viewerRole, viewerRules()...), role(ns, writerRole, writerRules...)}
	for _, entry := range []struct{ name, group string }{{viewerRole, c.ViewerGroup}, {writerRole, c.WriterGroup}} {
		if entry.group != "" {
			out = append(out, binding(ns, entry.name, entry.name, rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: "Group", Name: entry.group}))
		}
	}
	return out
}

func operatorObjects(c Config) []runtime.Object {
	ns, sys, name := c.Namespace, c.OperatorNamespace, "lnt-"+c.Namespace
	sa := &corev1.ServiceAccount{TypeMeta: typeMeta("v1", "ServiceAccount"), ObjectMeta: meta(sys, name)}
	subject := rbacv1.Subject{Kind: "ServiceAccount", Namespace: sys, Name: name}
	// The lease already exists. Do not grant create on arbitrary Leases in
	// the shared trusted operator namespace; an administrator can restore it.
	lease := &coordinationv1.Lease{TypeMeta: typeMeta("coordination.k8s.io/v1", "Lease"), ObjectMeta: meta(sys, name)}
	leaseRule := rule("coordination.k8s.io", []string{"leases"}, []string{"get", "update"})
	leaseRule.ResourceNames = []string{name}
	labels := map[string]string{"app.kubernetes.io/name": "luncur-native-tenant", "app.kubernetes.io/instance": ns}
	selector := &metav1.LabelSelector{MatchLabels: labels}
	replicas, user, grace, yes, no := int32(2), int64(65532), int64(45), true, false
	minAvailable := intstr.FromInt32(1)
	dep := &appsv1.Deployment{TypeMeta: typeMeta("apps/v1", "Deployment"), ObjectMeta: meta(sys, name),
		Spec: appsv1.DeploymentSpec{Replicas: &replicas, Selector: selector,
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{ServiceAccountName: name, TerminationGracePeriodSeconds: &grace,
					SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: &yes, RunAsUser: &user, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
					Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{
						Weight: 100, PodAffinityTerm: corev1.PodAffinityTerm{LabelSelector: selector, TopologyKey: "kubernetes.io/hostname"},
					}}}},
					Containers: []corev1.Container{{
						Name: "operator", Image: c.Image, ImagePullPolicy: corev1.PullIfNotPresent,
						Args:            []string{"operator", "--namespace=" + ns, "--lease-namespace=" + sys, "--lease-name=" + name, "--metrics-address=:9090"},
						Ports:           []corev1.ContainerPort{{Name: "metrics", ContainerPort: 9090}},
						StartupProbe:    &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/metrics", Port: intstr.FromInt32(9090)}}, PeriodSeconds: 2, FailureThreshold: 30},
						ReadinessProbe:  &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/metrics", Port: intstr.FromInt32(9090)}}, PeriodSeconds: 10, FailureThreshold: 3},
						LivenessProbe:   &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/metrics", Port: intstr.FromInt32(9090)}}, PeriodSeconds: 20, FailureThreshold: 3},
						Resources:       corev1.ResourceRequirements{Requests: resources("50m", "64Mi"), Limits: resources("1", "256Mi")},
						SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
					}},
				}},
		}}
	if c.LocalImage {
		dep.Spec.Template.Spec.Containers[0].ImagePullPolicy = corev1.PullNever
	}
	dep.Spec.Template.Annotations = map[string]string{"prometheus.io/scrape": "true", "prometheus.io/port": "9090", "prometheus.io/path": "/metrics"}
	pdb := &policyv1.PodDisruptionBudget{TypeMeta: typeMeta("policy/v1", "PodDisruptionBudget"), ObjectMeta: meta(sys, name),
		Spec: policyv1.PodDisruptionBudgetSpec{MinAvailable: &minAvailable, Selector: selector}}
	// The metrics listener is private by default. Administrators may add
	// narrowly scoped ingress from their monitoring pods.
	denyIngress := &networkingv1.NetworkPolicy{TypeMeta: typeMeta("networking.k8s.io/v1", "NetworkPolicy"), ObjectMeta: meta(sys, name),
		Spec: networkingv1.NetworkPolicySpec{PodSelector: *selector, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}}}
	rules := operatorRules()
	if c.Gateway {
		dep.Spec.Template.Spec.Containers[0].Args = append(dep.Spec.Template.Spec.Containers[0].Args, "--gateway")
		rules = append(rules, rule("gateway.networking.k8s.io", []string{"httproutes"}, []string{"get", "list", "watch", "create", "patch", "delete"}))
	}
	return []runtime.Object{sa, lease, role(sys, name, leaseRule), binding(sys, name, name, subject),
		role(ns, name, rules...), binding(ns, name, name, subject), denyIngress, pdb, dep}
}

// Objects builds typed Kubernetes resources without touching the cluster.
func Objects(c Config) ([]runtime.Object, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	out := append(securityObjects(c), accessObjects(c)...)
	return append(out, operatorObjects(c)...), nil
}

// Render emits deterministic multi-document YAML for review and GitOps. The
// output has no generated status, server fields, tokens or credentials.
func Render(c Config) ([]byte, error) {
	objs, err := Objects(c)
	if err != nil {
		return nil, err
	}
	return renderObjects(objs)
}

func renderObjects(objs []runtime.Object) ([]byte, error) {
	var buf bytes.Buffer
	for i, obj := range objs {
		data, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
		if err != nil {
			return nil, err
		}
		delete(data, "status")
		if metadata, ok := data["metadata"].(map[string]any); ok {
			delete(metadata, "creationTimestamp")
		}
		content, err := yaml.Marshal(data)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			buf.WriteString("---\n")
		}
		buf.Write(content)
	}
	return buf.Bytes(), nil
}

// Package nativepolicy renders an opt-in production release gate. Admission
// runs in Kubernetes itself; Luncur does not need a webhook or datastore.
package nativepolicy

import (
	"bytes"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	admission "k8s.io/api/admissionregistration/v1"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

type Config struct {
	Namespace, PublisherGroup, ApproverGroup string
	RegistryPrefixes                         []string
}

var repositoryComponent = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)

func validPrefix(prefix string) bool {
	if len(prefix) > 200 || !strings.HasSuffix(prefix, "/") {
		return false
	}
	parts := strings.Split(strings.TrimSuffix(prefix, "/"), "/")
	host := parts[0]
	if strings.Contains(host, ":") {
		h, port, err := net.SplitHostPort(host)
		n, numberErr := strconv.Atoi(port)
		if err != nil || numberErr != nil || n < 1 || n > 65535 {
			return false
		}
		host = h
	} else if host != "localhost" && !strings.Contains(host, ".") {
		// A bare first path element would imply Docker Hub, not a registry.
		return false
	}
	if len(validation.IsDNS1123Subdomain(host)) != 0 {
		return false
	}
	for _, part := range parts[1:] {
		if !repositoryComponent.MatchString(part) {
			return false
		}
	}
	return true
}

func validGroup(group string) bool {
	return group != "" && len(group) <= 128 && !strings.HasPrefix(group, "system:") &&
		strings.IndexFunc(group, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) == -1
}

func (c Config) validate() error {
	if len(validation.IsDNS1123Label(c.Namespace)) != 0 || c.Namespace == "default" || strings.HasPrefix(c.Namespace, "kube-") ||
		c.Namespace == "luncur-native-system" || c.Namespace == "luncur-system" || c.Namespace == "luncur-identity" || c.Namespace == "luncur-builds" {
		return fmt.Errorf("a dedicated workload namespace is required")
	}
	if !validGroup(c.PublisherGroup) || !validGroup(c.ApproverGroup) || c.PublisherGroup == c.ApproverGroup {
		return fmt.Errorf("distinct non-system publisher and approver groups are required")
	}
	if len(c.RegistryPrefixes) == 0 || len(c.RegistryPrefixes) > 16 {
		return fmt.Errorf("one to sixteen explicit registry/repository prefixes are required")
	}
	seen := make(map[string]bool, len(c.RegistryPrefixes))
	for _, prefix := range c.RegistryPrefixes {
		if !validPrefix(prefix) || seen[prefix] {
			return fmt.Errorf("invalid or duplicate registry prefix %q (use registry.example.com/team/)", prefix)
		}
		seen[prefix] = true
	}
	return nil
}

func meta(api, kind string) metav1.TypeMeta { return metav1.TypeMeta{APIVersion: api, Kind: kind} }

func policyAndBinding(c Config, suffix, resource string, validations ...admission.Validation) []runtime.Object {
	name := "luncur-release-" + suffix + "." + c.Namespace
	fail, exact, scope := admission.Fail, admission.Exact, admission.NamespacedScope
	selector := &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": c.Namespace}}
	match := &admission.MatchResources{
		MatchPolicy: &exact, NamespaceSelector: selector,
		ResourceRules: []admission.NamedRuleWithOperations{{RuleWithOperations: admission.RuleWithOperations{
			Operations: []admission.OperationType{admission.Create, admission.Update, admission.Delete},
			Rule:       admission.Rule{APIGroups: []string{"luncur.dev"}, APIVersions: []string{"v1alpha1"}, Resources: []string{resource}, Scope: &scope},
		}}},
	}
	p := &admission.ValidatingAdmissionPolicy{
		TypeMeta: meta("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy"), ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: admission.ValidatingAdmissionPolicySpec{FailurePolicy: &fail, MatchConstraints: match, Validations: validations},
	}
	b := &admission.ValidatingAdmissionPolicyBinding{
		TypeMeta: meta("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding"), ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: admission.ValidatingAdmissionPolicyBindingSpec{PolicyName: name,
			MatchResources:    &admission.MatchResources{NamespaceSelector: selector},
			ValidationActions: []admission.ValidationAction{admission.Deny, admission.Audit}},
	}
	return []runtime.Object{p, b}
}

func access(c Config, name, group, resource string, verbs []string) []runtime.Object {
	// Neither role grants the ability to alter admission, roles, Secrets,
	// workloads, status, or the other side of the release workflow.
	obj := metav1.ObjectMeta{Name: name, Namespace: c.Namespace}
	role := &rbac.Role{TypeMeta: meta("rbac.authorization.k8s.io/v1", "Role"), ObjectMeta: obj,
		Rules: []rbac.PolicyRule{
			{APIGroups: []string{"luncur.dev"}, Resources: []string{"applications", "releases"}, Verbs: []string{"get", "list", "watch"}},
			{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get", "list", "watch"}},
			{APIGroups: []string{"luncur.dev"}, Resources: []string{resource}, Verbs: verbs},
		}}
	if resource == "applications" {
		role.Rules = append(role.Rules, rbac.PolicyRule{APIGroups: []string{"luncur.dev"}, Resources: []string{"releases"}, Verbs: []string{"delete"}})
	}
	binding := &rbac.RoleBinding{TypeMeta: meta("rbac.authorization.k8s.io/v1", "RoleBinding"), ObjectMeta: obj,
		RoleRef:  rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: name},
		Subjects: []rbac.Subject{{APIGroup: rbac.GroupName, Kind: "Group", Name: group}}}
	return []runtime.Object{role, binding}
}

// Objects generates deterministic, explicit resources. No API interaction.
// CEL constants are escaped as string literals, not interpolated as code.
func Objects(c Config) ([]runtime.Object, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	pub, app := strconv.Quote(c.PublisherGroup), strconv.Quote(c.ApproverGroup)
	publisher := fmt.Sprintf("(%s in request.userInfo.groups && !(%s in request.userInfo.groups))", pub, app)
	approver := fmt.Sprintf("(%s in request.userInfo.groups && !(%s in request.userInfo.groups))", app, pub)
	// Allow the namespace lifecycle controller to clean up after an authorized
	// namespace deletion. Ordinary tenant roles cannot delete namespaces.
	terminating := "(request.operation == 'DELETE' && namespaceObject != null && namespaceObject.status.phase == 'Terminating')"
	prefixes := make([]string, 0, len(c.RegistryPrefixes))
	for _, prefix := range c.RegistryPrefixes {
		prefixes = append(prefixes, "object.spec.image.startsWith("+strconv.Quote(prefix)+")")
	}
	out := policyAndBinding(c, "application", "applications",
		admission.Validation{Expression: terminating + " || " + approver, Message: "Application mutations require the exclusive release approver group"},
		admission.Validation{Expression: "request.operation == 'DELETE' || (has(object.spec.releaseRef) && !has(object.spec.image))", Message: "protected Applications must select an immutable Release"})
	out = append(out, policyAndBinding(c, "artifact", "releases",
		admission.Validation{Expression: terminating + " || (request.operation == 'DELETE' ? " + approver + " : " + publisher + ")", Message: "Release publishing requires the exclusive publisher group; deletion requires the exclusive approver group"},
		admission.Validation{Expression: "request.operation == 'DELETE' || (" + strings.Join(prefixes, " || ") + ")", Message: "Release image must use an approved registry/repository prefix"})...)
	out = append(out, access(c, "luncur-release-publisher", c.PublisherGroup, "releases", []string{"create"})...)
	return append(out, access(c, "luncur-release-approver", c.ApproverGroup, "applications", []string{"create", "update", "patch", "delete"})...), nil
}

func Render(c Config) ([]byte, error) {
	objs, err := Objects(c)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for i, obj := range objs {
		data, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
		if err != nil {
			return nil, err
		}
		delete(data, "status")
		if m, ok := data["metadata"].(map[string]any); ok {
			delete(m, "creationTimestamp")
		}
		b, err := yaml.Marshal(data)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteString("---\n")
		}
		out.Write(b)
	}
	return out.Bytes(), nil
}

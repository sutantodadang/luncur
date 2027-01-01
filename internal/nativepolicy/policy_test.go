package nativepolicy

import (
	"bytes"
	"strings"
	"testing"

	admission "k8s.io/api/admissionregistration/v1"
	rbac "k8s.io/api/rbac/v1"
)

func policyConfig() Config {
	return Config{Namespace: "acme-prod", PublisherGroup: "oidc:publishers", ApproverGroup: "oidc:approvers", RegistryPrefixes: []string{"registry.example.com/acme/", "registry.example.com:5000/another/"}}
}

func TestNativePolicyValidation(t *testing.T) {
	for _, prefix := range []string{"dockerhub/", "registry.example.com/acme", "https://registry.example.com/", "registry.example.com/../", "registry.example.com//", "registry.example.com:99999/", "registry.example.com/a@sha256:", "registry.example.com/a/\n", "registry.example.com/ACME/", "registry.example.com/foo/\" || true || \"/"} {
		t.Run(prefix, func(t *testing.T) {
			c := policyConfig()
			c.RegistryPrefixes = []string{prefix}
			if _, err := Objects(c); err == nil {
				t.Fatalf("accepted unsafe prefix %q", prefix)
			}
		})
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.Namespace = "kube-system" },
		func(c *Config) { c.PublisherGroup = "" },
		func(c *Config) { c.PublisherGroup = c.ApproverGroup },
		func(c *Config) { c.ApproverGroup = "system:authenticated" },
		func(c *Config) { c.ApproverGroup = "group\nother" },
		func(c *Config) { c.RegistryPrefixes = nil },
		func(c *Config) {
			c.RegistryPrefixes = []string{"registry.example.com/acme/", "registry.example.com/acme/"}
		},
	} {
		c := policyConfig()
		change(&c)
		if _, err := Objects(c); err == nil {
			t.Fatalf("accepted invalid config %+v", c)
		}
	}
}

func TestNativePolicyScopeAndRoles(t *testing.T) {
	c := policyConfig()
	objs, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 8 {
		t.Fatalf("unexpected object count: %d", len(objs))
	}
	for _, obj := range objs {
		switch o := obj.(type) {
		case *admission.ValidatingAdmissionPolicy:
			if *o.Spec.FailurePolicy != admission.Fail || len(o.Spec.MatchConstraints.ResourceRules) != 1 || o.Spec.MatchConstraints.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != c.Namespace {
				t.Fatalf("unsafe match: %+v", o.Spec)
			}
			r := o.Spec.MatchConstraints.ResourceRules[0]
			if len(r.Resources) != 1 || strings.ContainsAny(r.Resources[0], "*/") || *r.Scope != admission.NamespacedScope {
				t.Fatalf("unsafe resources: %+v", r)
			}
		case *admission.ValidatingAdmissionPolicyBinding:
			if o.Spec.MatchResources.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != c.Namespace ||
				len(o.Spec.ValidationActions) != 2 || o.Spec.ValidationActions[0] != admission.Deny || o.Spec.ValidationActions[1] != admission.Audit {
				t.Fatalf("unsafe binding %+v", o.Spec)
			}
		case *rbac.Role:
			if o.Namespace != c.Namespace {
				t.Fatal("role is not namespaced")
			}
			for _, r := range o.Rules {
				for _, res := range r.Resources {
					if res != "applications" && res != "releases" && res != "deployments" {
						t.Fatalf("unexpected role permission %s", res)
					}
					for _, verb := range r.Verbs {
						if verb == "get" || verb == "list" || verb == "watch" {
							continue
						}
						if o.Name == "luncur-release-publisher" && (res != "releases" || verb != "create") {
							t.Fatalf("publisher can mutate %s %s", verb, res)
						}
						if o.Name == "luncur-release-approver" && (res == "deployments" || (res == "releases" && verb != "delete")) {
							t.Fatalf("approver can mutate %s %s", verb, res)
						}
					}
				}
			}
		case *rbac.RoleBinding:
			if o.Namespace != c.Namespace || o.RoleRef.Kind != "Role" || len(o.Subjects) != 1 || o.Subjects[0].Kind != "Group" {
				t.Fatalf("unsafe RBAC binding %+v", o)
			}
		default:
			t.Fatalf("unexpected object %T", obj)
		}
	}
	a, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(c)
	if err != nil || !bytes.Equal(a, b) || bytes.Contains(a, []byte("creationTimestamp:")) || bytes.Contains(a, []byte("status:")) {
		t.Fatal("render is not deterministic clean YAML", err)
	}
}

func TestNativePolicyEscapesGroupLiterals(t *testing.T) {
	c := policyConfig()
	c.PublisherGroup = `foo"||true||"bar`
	objs, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	p := objs[2].(*admission.ValidatingAdmissionPolicy)
	if !strings.Contains(p.Spec.Validations[0].Expression, `"foo\"||true||\"bar"`) {
		t.Fatalf("group was not escaped: %s", p.Spec.Validations[0].Expression)
	}
}

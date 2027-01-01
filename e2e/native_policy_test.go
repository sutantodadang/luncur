//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativepolicy"
	admission "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Verify production admission on real Kubernetes with intentionally broad
// namespace RBAC, so a denied request cannot merely be an RBAC denial.
func exerciseNativeReleasePolicy(t *testing.T, cfg *rest.Config, admin dynamic.Interface) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ns, open := "policy-"+string(uuid.NewUUID())[:8], "open-"+string(uuid.NewUUID())[:8]
	for _, name := range []string{ns, open} {
		if _, err := k.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			c, stop := context.WithTimeout(context.Background(), 15*time.Second)
			defer stop()
			_ = k.CoreV1().Namespaces().Delete(c, name, metav1.DeleteOptions{})
		})
	}
	pub, approve := "oidc:"+ns+":publisher", "oidc:"+ns+":approver"
	config := nativepolicy.Config{Namespace: ns, PublisherGroup: pub, ApproverGroup: approve, RegistryPrefixes: []string{"registry.example.com/acme/"}}
	objs, err := nativepolicy.Objects(config)
	if err != nil {
		t.Fatal(err)
	}
	policies := k.AdmissionregistrationV1().ValidatingAdmissionPolicies()
	bindings := k.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings()
	for _, obj := range objs {
		switch o := obj.(type) {
		case *admission.ValidatingAdmissionPolicy:
			if _, err := policies.Create(ctx, o, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				c, stop := context.WithTimeout(context.Background(), 15*time.Second)
				defer stop()
				_ = policies.Delete(c, o.Name, metav1.DeleteOptions{})
			})
		case *admission.ValidatingAdmissionPolicyBinding:
			if _, err := bindings.Create(ctx, o, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				c, stop := context.WithTimeout(context.Background(), 15*time.Second)
				defer stop()
				_ = bindings.Delete(c, o.Name, metav1.DeleteOptions{})
			})
		case *rbac.Role:
			if _, err := k.RbacV1().Roles(o.Namespace).Create(ctx, o, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		case *rbac.RoleBinding:
			if _, err := k.RbacV1().RoleBindings(o.Namespace).Create(ctx, o, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	role := "test-overbroad-writer"
	if _, err := k.RbacV1().Roles(ns).Create(ctx, &rbac.Role{ObjectMeta: metav1.ObjectMeta{Name: role},
		Rules: []rbac.PolicyRule{{APIGroups: []string{"luncur.dev"}, Resources: []string{"applications", "releases"}, Verbs: []string{"get", "create", "update", "patch", "delete"}}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.RbacV1().RoleBindings(ns).Create(ctx, &rbac.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: role},
		RoleRef:  rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: role},
		Subjects: []rbac.Subject{{APIGroup: rbac.GroupName, Kind: "Group", Name: pub}, {APIGroup: rbac.GroupName, Kind: "Group", Name: approve}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	user := func(groups ...string) dynamic.Interface {
		t.Helper()
		c := rest.CopyConfig(cfg)
		c.Impersonate = rest.ImpersonationConfig{UserName: "test-" + string(uuid.NewUUID())[:8], Groups: append(groups, "system:authenticated")}
		d, err := dynamic.NewForConfig(c)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	publisher, approver, dual := user(pub), user(approve), user(pub, approve)
	release := func(name, prefix string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": native.APIVersion, "kind": native.ReleaseKind, "metadata": map[string]any{"name": name, "namespace": ns},
			"spec": map[string]any{"image": prefix + "demo@sha256:" + strings.Repeat("a", 64)},
		}}
	}
	dry := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}}
	denied := func(err error, message string) bool {
		return err != nil && strings.Contains(err.Error(), message) && (apierrors.IsInvalid(err) || apierrors.IsForbidden(err))
	}
	// Admission bindings are asynchronously observed. Poll a real dry-run
	// until the exact policy failure confirms enforcement, never just a 403.
	if err := wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		_, err := publisher.Resource(native.ReleaseGVR).Namespace(ns).Create(ctx, release("bad", "registry.example.com.evil/acme/"), dry)
		return denied(err, "approved registry/repository prefix"), nil
	}); err != nil {
		t.Fatal("release policy was not enforced", err)
	}
	for _, obj := range objs {
		if p, ok := obj.(*admission.ValidatingAdmissionPolicy); ok {
			if err := wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
				live, err := policies.Get(ctx, p.Name, metav1.GetOptions{})
				if err != nil {
					return false, err
				}
				if live.Status.TypeChecking == nil || live.Status.ObservedGeneration != live.Generation {
					return false, nil
				}
				if len(live.Status.TypeChecking.ExpressionWarnings) > 0 {
					t.Fatalf("policy type-check warnings: %+v", live.Status.TypeChecking.ExpressionWarnings)
				}
				return true, nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	rel, err := publisher.Resource(native.ReleaseGVR).Namespace(ns).Create(ctx, release("version-a", "registry.example.com/acme/"), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = approver.Resource(native.ReleaseGVR).Namespace(ns).Create(ctx, release("version-b", "registry.example.com/acme/"), dry)
	if !denied(err, "exclusive publisher group") {
		t.Fatalf("approver could publish: %v", err)
	}
	_, err = dual.Resource(native.ReleaseGVR).Namespace(ns).Create(ctx, release("version-c", "registry.example.com/acme/"), dry)
	if !denied(err, "exclusive publisher group") {
		t.Fatalf("dual group could publish: %v", err)
	}
	app := func(name, namespace string, spec map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": native.APIVersion, "kind": native.Kind, "metadata": map[string]any{"name": name, "namespace": namespace}, "spec": spec}}
	}
	releaseSpec := map[string]any{"kind": "worker", "replicas": int64(0), "releaseRef": map[string]any{"name": rel.GetName(), "uid": string(rel.GetUID())}}
	_, err = publisher.Resource(native.ApplicationGVR).Namespace(ns).Create(ctx, app("web", ns, releaseSpec), dry)
	if !denied(err, "exclusive release approver group") {
		t.Fatalf("publisher could deploy: %v", err)
	}
	_, err = dual.Resource(native.ApplicationGVR).Namespace(ns).Create(ctx, app("web", ns, releaseSpec), dry)
	if !denied(err, "exclusive release approver group") {
		t.Fatalf("dual group could deploy: %v", err)
	}
	imageSpec := map[string]any{"kind": "worker", "replicas": int64(0), "image": "registry.example.com/acme/demo:latest"}
	_, err = approver.Resource(native.ApplicationGVR).Namespace(ns).Create(ctx, app("web", ns, imageSpec), dry)
	if !denied(err, "must select an immutable Release") {
		t.Fatalf("approver could bypass Release: %v", err)
	}
	if _, err = approver.Resource(native.ApplicationGVR).Namespace(ns).Create(ctx, app("web", ns, releaseSpec), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	_, err = publisher.Resource(native.ApplicationGVR).Namespace(ns).Patch(ctx, "web", types.MergePatchType, []byte(`{"spec":{"replicas":1}}`), metav1.PatchOptions{})
	if !denied(err, "exclusive release approver group") {
		t.Fatalf("publisher could patch: %v", err)
	}
	err = publisher.Resource(native.ReleaseGVR).Namespace(ns).Delete(ctx, "version-a", metav1.DeleteOptions{})
	if !denied(err, "deletion requires the exclusive approver group") {
		t.Fatalf("publisher could delete Release: %v", err)
	}
	err = publisher.Resource(native.ApplicationGVR).Namespace(ns).Delete(ctx, "web", metav1.DeleteOptions{})
	if !denied(err, "exclusive release approver group") {
		t.Fatalf("publisher could delete Application: %v", err)
	}
	if _, err = approver.Resource(native.ApplicationGVR).Namespace(ns).Patch(ctx, "web", types.MergePatchType, []byte(`{"spec":{"replicas":2}}`), metav1.PatchOptions{}); err != nil {
		t.Fatal(err)
	}
	second, err := publisher.Resource(native.ReleaseGVR).Namespace(ns).Create(ctx, release("version-next", "registry.example.com/acme/"), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ref, err := native.PromoteRelease(ctx, approver, ns, "web", second.GetName()); err != nil || ref.UID != second.GetUID() {
		t.Fatalf("approved promotion failed: %+v %v", ref, err)
	}
	if _, err := native.PromoteRelease(ctx, publisher, ns, "web", rel.GetName()); !denied(err, "exclusive release approver group") {
		t.Fatalf("publisher could promote: %v", err)
	}
	// The policy must not change native mode in any other namespace.
	if _, err = admin.Resource(native.ApplicationGVR).Namespace(open).Create(ctx, app("web", open, imageSpec), dry); err != nil {
		t.Fatal("policy leaked to unprotected namespace", err)
	}
}

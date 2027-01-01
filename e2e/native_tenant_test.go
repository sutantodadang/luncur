//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativetenant"
	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/yaml"
)

// Called from the native operator test while its CRDs are installed. No
// controller image is required: the generated Deployment is server dry-run
// validated, and policy/RBAC objects are applied to disposable namespaces.
func exerciseNativeTenant(t *testing.T, cfg *rest.Config) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := string(uuid.NewUUID())[:8]
	sys, a, b := "lnt-system-"+id, "lnt-a-"+id, "lnt-b-"+id
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sys}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	cleanup := func(ns string) {
		t.Cleanup(func() {
			c, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			_ = client.CoreV1().Namespaces().Delete(c, ns, metav1.DeleteOptions{})
		})
	}
	cleanup(sys)
	for _, ns := range []string{a, b} {
		c := nativetenant.DefaultConfig()
		c.Namespace, c.OperatorNamespace, c.Image = ns, sys, "example.invalid/luncur:tenant-test"
		c.ViewerGroup, c.WriterGroup = "oidc:"+ns+":read", "oidc:"+ns+":write"
		if ns == a {
			c.Gateway, c.GatewayNamespace, c.GatewayLabelKey, c.GatewayLabelValue, c.GatewayPorts = true, sys, "app", "gateway", []int32{8080}
		}
		objs, err := nativetenant.Objects(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, obj := range objs {
			// Use a small quota to exercise real admission without creating
			// 25 objects or starting an operator workload.
			if quota, ok := obj.(*corev1.ResourceQuota); ok {
				quota.Spec.Hard["count/applications.luncur.dev"] = resource.MustParse("1")
				// The Kind fixture does not install Gateway API CRDs. Admission
				// tests prove scoped route RBAC and policy shape, not live routes.
				delete(quota.Spec.Hard, "count/httproutes.gateway.networking.k8s.io")
				if ns == a {
					if err := waitForQuotaDiscovery(ctx, client, sys, quota); err != nil {
						t.Fatal("quota evaluator discovery:", err)
					}
				}
			}
			if err := createTenantTestObject(ctx, client, obj); err != nil {
				t.Fatalf("apply %T for %s: %v", obj, ns, err)
			}
			if _, ok := obj.(*corev1.Namespace); ok {
				cleanup(ns)
			}
		}
	}
	// Verify the actual tenant quota, not the discovery probe. The controller
	// calculates usage asynchronously after admission.
	for _, ns := range []string{a, b} {
		if err := waitForQuotaStatus(ctx, client, ns, "luncur-tenant-budget"); err != nil {
			t.Fatal("tenant quota not active:", err)
		}
	}
	user := func(username string, groups ...string) *rest.Config {
		c := rest.CopyConfig(cfg)
		c.Impersonate = rest.ImpersonationConfig{UserName: username, Groups: append(groups, "system:authenticated")}
		return c
	}
	dyn := func(c *rest.Config) dynamic.Interface {
		t.Helper()
		d, err := dynamic.NewForConfig(c)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	kube := func(c *rest.Config) kubernetes.Interface {
		t.Helper()
		k, err := kubernetes.NewForConfig(c)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	viewer := dyn(user("viewer-"+id, "oidc:"+a+":read"))
	writerCfg := user("writer-"+id, "oidc:"+a+":write")
	writer, writerKube := dyn(writerCfg), kube(writerCfg)
	app := func(name string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": native.APIVersion, "kind": native.Kind,
			"metadata": map[string]any{"name": name},
			"spec":     map[string]any{"kind": "worker", "image": "nginxinc/nginx-unprivileged:1.28-alpine"},
		}}
	}
	if err := wait.PollUntilContextCancel(ctx, 250*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		_, v := viewer.Resource(native.ApplicationGVR).Namespace(a).List(ctx, metav1.ListOptions{})
		_, w := writer.Resource(native.ApplicationGVR).Namespace(a).List(ctx, metav1.ListOptions{})
		return v == nil && w == nil, nil
	}); err != nil {
		t.Fatal("tenant team roles not active:", err)
	}
	forbidden := func(label string, err error) {
		t.Helper()
		if !apierrors.IsForbidden(err) {
			t.Fatalf("%s: expected Forbidden, got %v", label, err)
		}
	}
	_, err = viewer.Resource(native.ApplicationGVR).Namespace(a).Create(ctx, app("viewer"), metav1.CreateOptions{})
	forbidden("viewer mutation", err)
	_, err = viewer.Resource(native.ApplicationGVR).Namespace(b).List(ctx, metav1.ListOptions{})
	forbidden("viewer cross-tenant list", err)
	_, err = writer.Resource(native.ApplicationGVR).Namespace(b).Create(ctx, app("cross"), metav1.CreateOptions{})
	forbidden("writer cross-tenant create", err)
	_, err = writerKube.CoreV1().Secrets(a).List(ctx, metav1.ListOptions{})
	forbidden("writer direct secret access", err)
	_, err = writerKube.CoreV1().Pods(a).Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "forbidden"}}, metav1.CreateOptions{})
	forbidden("writer direct pod creation", err)
	err = writerKube.NetworkingV1().NetworkPolicies(a).Delete(ctx, "luncur-deny-by-default", metav1.DeleteOptions{})
	forbidden("writer removing network policy", err)
	first, err := writer.Resource(native.ApplicationGVR).Namespace(a).Create(ctx, app("first"), metav1.CreateOptions{})
	if err != nil {
		t.Fatal("writer should be able to create own Application:", err)
	}
	// Use a synthetic legacy addon Service in the second disposable namespace.
	// No credential or actual stateful workload is required for this admission test.
	labels := map[string]string{"app.kubernetes.io/managed-by": "luncur", "luncur.dev/addon": "db"}
	svc, err := client.CoreV1().Services(b).Create(ctx, &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "addon-db", Labels: labels},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: corev1.ClusterIPNone, Selector: labels, Ports: []corev1.ServicePort{{Protocol: corev1.ProtocolTCP, Port: 5432, TargetPort: intstr.FromInt32(5432)}}},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal("create disposable dependency Service:", err)
	}
	data, err := nativetenant.RenderLegacyDependency(ctx, client, dyn(cfg), nativetenant.LegacyDependency{
		Namespace: a, Application: "first", ApplicationUID: first.GetUID(), LegacyNamespace: b, Service: svc.Name, ServiceUID: svc.UID, Port: 5432,
	})
	if err != nil {
		t.Fatal("render scoped dependency:", err)
	}
	var policy networkingv1.NetworkPolicy
	if err = yaml.Unmarshal(data, &policy); err != nil {
		t.Fatal(err)
	}
	if _, err = client.NetworkingV1().NetworkPolicies(a).Create(ctx, &policy, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}}); err != nil {
		t.Fatal("dependency policy admission:", err)
	}
	if _, err = writerKube.NetworkingV1().NetworkPolicies(a).Create(ctx, &policy, metav1.CreateOptions{}); !apierrors.IsForbidden(err) {
		t.Fatalf("writer must not grant its own egress: %v", err)
	}
	_, err = writer.Resource(native.ApplicationGVR).Namespace(a).Create(ctx, app("second"), metav1.CreateOptions{})
	forbidden("Application quota", err)
	if !strings.Contains(err.Error(), "exceeded quota") || !strings.Contains(err.Error(), "luncur-tenant-budget") {
		t.Fatalf("second create did not hit resource quota: %v", err)
	}
	operator := kube(user("system:serviceaccount:"+sys+":lnt-"+a, "system:serviceaccounts", "system:serviceaccounts:"+sys))
	if _, err := operator.CoordinationV1().Leases(sys).Get(ctx, "lnt-"+a, metav1.GetOptions{}); err != nil {
		t.Fatal("operator cannot read own lease:", err)
	}
	_, err = operator.CoordinationV1().Leases(sys).Get(ctx, "lnt-"+b, metav1.GetOptions{})
	forbidden("operator reading another tenant's lease", err)
	_, err = operator.CoordinationV1().Leases(sys).Create(ctx, &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: "arbitrary"}}, metav1.CreateOptions{})
	forbidden("operator arbitrary lease creation", err)
	_, err = operator.AppsV1().Deployments(b).List(ctx, metav1.ListOptions{})
	forbidden("operator cross-tenant deployments", err)
	_, err = operator.CoreV1().Secrets(a).List(ctx, metav1.ListOptions{})
	forbidden("operator direct secret read", err)
	// SelfSubjectAccessReview checks permissions even without the Gateway CRD
	// on this Kind fixture. Only the opt-in operator can write HTTPRoutes.
	review := func(identity kubernetes.Interface, ns, resource string, expected bool) {
		t.Helper()
		result, e := identity.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
			Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: ns, Verb: "create", Group: "gateway.networking.k8s.io", Resource: resource}},
		}, metav1.CreateOptions{})
		if e != nil || result.Status.Allowed != expected {
			t.Fatalf("Gateway authorization for %s/%s: expected %v, got %+v / %v", ns, resource, expected, result, e)
		}
	}
	review(operator, a, "httproutes", true)
	review(operator, b, "httproutes", false)
	review(operator, a, "gateways", false)
	review(writerKube, a, "httproutes", false)
	privateOperator := kube(user("system:serviceaccount:"+sys+":lnt-"+b, "system:serviceaccounts", "system:serviceaccounts:"+sys))
	review(privateOperator, b, "httproutes", false)

	yes, no := true, false
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "admission-probe"}, Spec: corev1.PodSpec{
		SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: &yes, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
		Containers: []corev1.Container{{Name: "probe", Image: "example.invalid/probe", SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		}}},
	}}
	dry := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}}
	admitted, err := client.CoreV1().Pods(a).Create(ctx, pod, dry)
	if err != nil {
		t.Fatal("restricted Pod with defaults was rejected:", err)
	}
	got := admitted.Spec.Containers[0].Resources
	cpu, memory := got.Requests[corev1.ResourceCPU], got.Limits[corev1.ResourceMemory]
	if cpu.Cmp(resource.MustParse("50m")) != 0 || memory.Cmp(resource.MustParse("256Mi")) != 0 {
		t.Fatalf("LimitRange did not default resource requirements: %v", got)
	}
	// API validation rejects privileged=true combined with escalation=false
	// before Pod Security admission runs. Supply a structurally valid
	// privileged pod so the rejection actually establishes tenant policy.
	pod.Spec.Containers[0].SecurityContext.Privileged = &yes
	pod.Spec.Containers[0].SecurityContext.AllowPrivilegeEscalation = &yes
	_, err = client.CoreV1().Pods(a).Create(ctx, pod, dry)
	forbidden("privileged tenant pod", err)
	if !strings.Contains(err.Error(), "PodSecurity") {
		t.Fatalf("privileged pod was not rejected by Pod Security: %v", err)
	}
}

// CRDs are established before their quota evaluators are necessarily
// registered: the Kubernetes quota controller periodically discovers new
// resources. A quota created too early can have hard limits but missing usage
// until its next resync. Use fresh, disposable probes with the exact generated
// budget to establish readiness before creating the actual tenant quota. This
// does not edit quota status, relax the budget, or impersonate the controller.
func waitForQuotaDiscovery(ctx context.Context, client kubernetes.Interface, ns string, budget *corev1.ResourceQuota) error {
	var last error
	for attempt := 0; ctx.Err() == nil; attempt++ {
		name := fmt.Sprintf("luncur-quota-discovery-%d", attempt)
		probe := &corev1.ResourceQuota{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec:       *budget.Spec.DeepCopy(),
		}
		quotas := client.CoreV1().ResourceQuotas(ns)
		if _, err := quotas.Create(ctx, probe, metav1.CreateOptions{}); err != nil {
			return err
		}
		probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		last = waitForQuotaStatus(probeCtx, client, ns, name)
		cancel()
		if err := quotas.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete discovery probe: %w", err)
		}
		if last == nil {
			return nil
		}
	}
	return fmt.Errorf("quota discovery did not converge: %w (last probe: %v)", ctx.Err(), last)
}

func waitForQuotaStatus(ctx context.Context, client kubernetes.Interface, ns, name string) error {
	var missing []string
	var last error
	err := wait.PollUntilContextCancel(ctx, 250*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		q, err := client.CoreV1().ResourceQuotas(ns).Get(ctx, name, metav1.GetOptions{})
		last = err
		if err != nil {
			return false, nil
		}
		missing = nil
		for resourceName, want := range q.Spec.Hard {
			if hard, ok := q.Status.Hard[resourceName]; !ok || hard.Cmp(want) != 0 {
				missing = append(missing, "hard:"+string(resourceName))
			}
			if _, ok := q.Status.Used[resourceName]; !ok {
				missing = append(missing, "used:"+string(resourceName))
			}
		}
		sort.Strings(missing)
		return len(missing) == 0, nil
	})
	if err != nil {
		return fmt.Errorf("quota %s/%s: %w; missing=%v; last get=%v", ns, name, err, missing, last)
	}
	return nil
}

// Explicit typed create calls make the server validate the actual rendered
// resource types; only the Deployment/PDB are dry-run to avoid new Pods.
func createTenantTestObject(ctx context.Context, client kubernetes.Interface, obj runtime.Object) error {
	opts := metav1.CreateOptions{}
	dry := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}}
	switch o := obj.(type) {
	case *corev1.Namespace:
		_, err := client.CoreV1().Namespaces().Create(ctx, o, opts)
		return err
	case *corev1.ResourceQuota:
		_, err := client.CoreV1().ResourceQuotas(o.Namespace).Create(ctx, o, opts)
		return err
	case *corev1.LimitRange:
		_, err := client.CoreV1().LimitRanges(o.Namespace).Create(ctx, o, opts)
		return err
	case *networkingv1.NetworkPolicy:
		_, err := client.NetworkingV1().NetworkPolicies(o.Namespace).Create(ctx, o, opts)
		return err
	case *corev1.ServiceAccount:
		_, err := client.CoreV1().ServiceAccounts(o.Namespace).Create(ctx, o, opts)
		return err
	case *coordinationv1.Lease:
		_, err := client.CoordinationV1().Leases(o.Namespace).Create(ctx, o, opts)
		return err
	case *rbacv1.Role:
		_, err := client.RbacV1().Roles(o.Namespace).Create(ctx, o, opts)
		return err
	case *rbacv1.RoleBinding:
		_, err := client.RbacV1().RoleBindings(o.Namespace).Create(ctx, o, opts)
		return err
	case *appsv1.Deployment:
		_, err := client.AppsV1().Deployments(o.Namespace).Create(ctx, o, dry)
		return err
	case *policyv1.PodDisruptionBudget:
		_, err := client.PolicyV1().PodDisruptionBudgets(o.Namespace).Create(ctx, o, dry)
		return err
	default:
		return fmt.Errorf("unexpected tenant object %T", obj)
	}
}

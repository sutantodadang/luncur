//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// TestNativePanelHA runs an opt-in single-node panel pod-loss drill with the
// real shipped binary image. Multi-node node loss and API partitions remain
// separate lab evidence documented in docs/operations/native-acceptance.md.
func TestNativePanelHA(t *testing.T) {
	if os.Getenv("KUBECONFIG") == "" || os.Getenv("LUNCUR_NATIVE_HA_TEST_IMAGE") == "" {
		t.Skip("set KUBECONFIG and LUNCUR_NATIVE_HA_TEST_IMAGE on a disposable cluster")
	}
	if os.Getenv("LUNCUR_NATIVE_PANEL_HA_E2E") != "1" {
		t.Skip("set LUNCUR_NATIVE_PANEL_HA_E2E=1 to run the disposable HA drill")
	}
	image := os.Getenv("LUNCUR_NATIVE_HA_TEST_IMAGE")
	if strings.ContainsAny(image, " \t\r\n\"'{}[],#") {
		t.Fatal("invalid HA image reference")
	}
	kubeconfig := os.Getenv("KUBECONFIG")
	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	id := string(uuid.NewUUID())[:8]
	appsNS, panelNS := "panel-apps-"+id, "panel-system-"+id
	for _, ns := range []string{appsNS, panelNS} {
		ns := ns
		if _, err := kube.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			if err := kube.CoreV1().Namespaces().Delete(cleanup, ns, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				t.Errorf("cleanup namespace %s: %v", ns, err)
			}
		})
	}
	saName := "panel"
	if _, err := kube.CoreV1().ServiceAccounts(panelNS).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: saName, Namespace: panelNS}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	role := &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: "panel-read", Namespace: appsNS},
		Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{native.Group}, Resources: []string{"applications"}, Verbs: []string{"get", "list", "watch"},
		}},
	}
	if _, err := kube.RbacV1().Roles(appsNS).Create(ctx, role, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "panel-read", Namespace: appsNS},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: saName, Namespace: panelNS}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "panel-read"},
	}
	if _, err := kube.RbacV1().RoleBindings(appsNS).Create(ctx, binding, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	scopes := fmt.Sprintf(`[{"project":"drill","environment":"prod","namespace":%q}]`, appsNS)
	if _, err := kube.CoreV1().ConfigMaps(panelNS).Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "panel-scopes", Namespace: panelNS},
		Data:       map[string]string{"scopes.json": scopes},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	replicas := int32(2)
	labels := map[string]string{"app.kubernetes.io/name": "luncur-native-panel-ha"}
	probe := func(path string) *corev1.Probe {
		return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstrFromInt(8080)}}, PeriodSeconds: 1, FailureThreshold: 30}
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "panel", Namespace: panelNS},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RollingUpdateDeploymentStrategyType, RollingUpdate: &appsv1.RollingUpdateDeployment{MaxUnavailable: intstrPtr(intstr.FromInt32(0)), MaxSurge: intstrPtr(intstr.FromInt32(1))}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					ServiceAccountName: saName,
					Containers: []corev1.Container{{
						Name: "panel", Image: image,
						Args:           []string{"serve", "--profile=native", "--listen=:8080", "--scope-config=/etc/luncur/scopes.json"},
						Ports:          []corev1.ContainerPort{{Name: "http", ContainerPort: 8080}},
						ReadinessProbe: probe("/readyz"), LivenessProbe: probe("/livez"), StartupProbe: probe("/startupz"),
						VolumeMounts: []corev1.VolumeMount{{Name: "scopes", MountPath: "/etc/luncur", ReadOnly: true}},
					}},
					Volumes: []corev1.Volume{{Name: "scopes", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "panel-scopes"}}}}},
				},
			},
		},
	}
	if _, err := kube.AppsV1().Deployments(panelNS).Create(ctx, dep, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := kube.CoreV1().Services(panelNS).Create(ctx, &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "panel", Namespace: panelNS},
		Spec:       corev1.ServiceSpec{Selector: labels, Ports: []corev1.ServicePort{{Name: "http", Port: 8080, TargetPort: intstrFromInt(8080)}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	readyPods := func() ([]corev1.Pod, error) {
		list, err := kube.CoreV1().Pods(panelNS).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + labels["app.kubernetes.io/name"]})
		if err != nil {
			return nil, err
		}
		var ready []corev1.Pod
		for _, pod := range list.Items {
			if pod.DeletionTimestamp != nil {
				continue
			}
			for _, c := range pod.Status.Conditions {
				if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
					ready = append(ready, pod)
				}
			}
		}
		sort.Slice(ready, func(i, j int) bool { return ready[i].Name < ready[j].Name })
		return ready, nil
	}
	if err := wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(context.Context) (bool, error) {
		pods, err := readyPods()
		return err == nil && len(pods) == 2, err
	}); err != nil {
		t.Fatalf("waiting for two ready panel replicas: %v", err)
	}
	proxy := func(path string) (string, error) {
		cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", kubeconfig, "get", "--raw",
			fmt.Sprintf("/api/v1/namespaces/%s/services/http:panel:8080/proxy%s", panelNS, path))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for i := 0; i < 5; i++ {
		if out, err := proxy("/readyz"); err != nil || !strings.Contains(string(out), "ready") {
			t.Fatalf("pre-failure panel readiness request %d: %v %q", i, err, out)
		}
	}
	pods, err := readyPods()
	if err != nil {
		t.Fatal(err)
	}
	victim := pods[0]
	zero := int64(0)
	if err := kube.CoreV1().Pods(panelNS).Delete(ctx, victim.Name, metav1.DeleteOptions{GracePeriodSeconds: &zero}); err != nil {
		t.Fatal(err)
	}
	var survivors []corev1.Pod
	if err := wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(context.Context) (bool, error) {
		current, err := readyPods()
		if err != nil || len(current) != 2 {
			return false, err
		}
		fresh := false
		for _, pod := range current {
			if pod.UID != victim.UID {
				fresh = true
			}
		}
		survivors = current
		return fresh, nil
	}); err != nil {
		t.Fatalf("waiting for panel replacement replica: %v", err)
	}
	for i := 0; i < 5; i++ {
		if out, err := proxy("/readyz"); err != nil || !strings.Contains(string(out), "ready") {
			t.Fatalf("post-failure panel readiness request %d: %v %q", i, err, out)
		}
	}
	t.Logf("panel HA pod-loss drill passed: killed %s, ready replicas now %s", victim.Name, podNames(survivors))
}

func intstrPtr(v intstr.IntOrString) *intstr.IntOrString { return &v }

func intstrFromInt(v int32) intstr.IntOrString { return intstr.FromInt32(v) }

func podNames(pods []corev1.Pod) string {
	names := make([]string, 0, len(pods))
	for _, p := range pods {
		names = append(names, p.Name)
	}
	return strings.Join(names, ",")
}

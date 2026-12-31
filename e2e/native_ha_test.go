//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	corev1 "k8s.io/api/core/v1"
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

// Run the shipping commands with their actual namespace RBAC and Lease rather
// than simulating election in process. Called after CRDs have been established.
func exerciseNativeReplicaFailover(t *testing.T, cfgPath string, cfg *rest.Config, client dynamic.Interface) {
	t.Helper()
	image := os.Getenv("LUNCUR_NATIVE_HA_TEST_IMAGE")
	if image == "" {
		t.Skip("LUNCUR_NATIVE_HA_TEST_IMAGE not set")
	}
	if strings.ContainsAny(image, " \t\r\n\"'{}[],#") {
		t.Fatal("invalid HA image reference")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := string(uuid.NewUUID())[:8]
	systemNS, appNS := "ha-system-"+id, "ha-apps-"+id
	// Refuse to touch any existing namespaces; cleanup only what this test owns.
	for _, ns := range []string{systemNS, appNS} {
		if _, err := kube.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{"pod-security.kubernetes.io/enforce": "restricted"}},
		}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			if err := kube.CoreV1().Namespaces().Delete(cleanup, ns, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				t.Errorf("cleaning namespace %s: %v", ns, err)
			}
		})
	}
	for _, file := range []string{"native/operator.yaml", "native-dashboard/base/dashboard.yaml"} {
		raw, err := os.ReadFile(filepath.Join("..", "deploy", file))
		if err != nil {
			t.Fatal(err)
		}
		rendered := strings.NewReplacer("luncur-native-system", systemNS, "luncur-apps", appNS, "luncur-native:dev", image).Replace(string(raw))
		cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", cfgPath, "apply", "-f", "-")
		cmd.Stdin = strings.NewReader(rendered)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("apply %s: %v: %s", file, err, out)
		}
	}

	poll := func(description string, limit time.Duration, condition wait.ConditionWithContextFunc) {
		t.Helper()
		deadline, stop := context.WithTimeout(ctx, limit)
		defer stop()
		if err := wait.PollUntilContextCancel(deadline, 500*time.Millisecond, true, condition); err != nil {
			t.Fatalf("%s: %v", description, err)
		}
	}
	const operator = "luncur-native"
	const dashboard = "luncur-native-dashboard"
	deployments := kube.AppsV1().Deployments(systemNS)
	pods := kube.CoreV1().Pods(systemNS)
	readyPods := func(name string) ([]string, error) {
		list, err := pods.List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + name})
		if err != nil {
			return nil, err
		}
		var ready []string
		for _, pod := range list.Items {
			if pod.DeletionTimestamp != nil {
				continue
			}
			for _, cond := range pod.Status.Conditions {
				if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
					ready = append(ready, pod.Name)
				}
			}
		}
		sort.Strings(ready)
		return ready, nil
	}
	awaitReplicas := func(name string) {
		t.Helper()
		poll("two ready replicas: "+name, 90*time.Second, func(ctx context.Context) (bool, error) {
			dep, err := deployments.Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return false, err
			}
			return dep.Status.ObservedGeneration == dep.Generation && dep.Status.UpdatedReplicas == 2 &&
				dep.Status.ReadyReplicas == 2 && dep.Status.AvailableReplicas == 2 && dep.Status.Replicas == 2, nil
		})
	}
	awaitReplicas(operator)
	awaitReplicas(dashboard)
	awaitLeader := func(previous string) string {
		t.Helper()
		var leader string
		poll("live Lease holder different from "+previous, 45*time.Second, func(ctx context.Context) (bool, error) {
			lease, err := kube.CoordinationV1().Leases(systemNS).Get(ctx, operator, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if lease.Spec.HolderIdentity == nil {
				return false, nil
			}
			leader, _, _ = strings.Cut(*lease.Spec.HolderIdentity, "_")
			ready, err := readyPods(operator)
			for _, pod := range ready {
				if pod == leader && leader != previous {
					return true, nil
				}
			}
			return false, err
		})
		return leader
	}
	leader := awaitLeader("")
	t.Logf("initial leader: %s", leader)
	apps := client.Resource(native.ApplicationGVR).Namespace(appNS)
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.Kind,
		"metadata": map[string]any{"name": "web", "namespace": appNS},
		"spec":     map[string]any{"image": "nginxinc/nginx-unprivileged:1.28-alpine", "port": int64(8080), "replicas": int64(1)},
	}}
	if _, err := apps.Create(ctx, app, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	appDeployments := kube.AppsV1().Deployments(appNS)
	awaitApp := func(replicas int64) types.UID {
		t.Helper()
		var uid types.UID
		poll(fmt.Sprintf("web ready at generation and %d replicas", replicas), 60*time.Second, func(ctx context.Context) (bool, error) {
			obj, err := apps.Get(ctx, "web", metav1.GetOptions{})
			if err != nil {
				return false, err
			}
			phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
			n, _, _ := unstructured.NestedInt64(obj.Object, "status", "availableReplicas")
			g, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
			if phase != "Ready" || n != replicas || g != obj.GetGeneration() {
				return false, nil
			}
			dep, err := appDeployments.Get(ctx, "native-web", metav1.GetOptions{})
			if err != nil {
				return false, err
			}
			uid = dep.UID
			return dep.Status.AvailableReplicas == int32(replicas), nil
		})
		return uid
	}
	scale := func(n int64) {
		t.Helper()
		if _, err := apps.Patch(ctx, "web", types.MergePatchType, fmt.Appendf(nil, `{"spec":{"replicas":%d}}`, n), metav1.PatchOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	uid := awaitApp(1)
	// Delete the real Lease holder, then write desired state before waiting for
	// election. The replacement must reconstruct state from the API.
	zero := int64(0)
	if err := pods.Delete(ctx, leader, metav1.DeleteOptions{GracePeriodSeconds: &zero}); err != nil {
		t.Fatal(err)
	}
	scale(2)
	successor := awaitLeader(leader)
	t.Logf("successor: %s", successor)
	if awaitApp(2) != uid {
		t.Fatal("failover recreated the existing application deployment")
	}
	awaitReplicas(operator)

	dashPods, err := readyPods(dashboard)
	if err != nil || len(dashPods) != 2 {
		t.Fatalf("expected two dashboard pods: %v, %v", dashPods, err)
	}
	firstURL := forwardNativeDashboard(t, ctx, cfgPath, systemNS, dashPods[0])
	secondURL := forwardNativeDashboard(t, ctx, cfgPath, systemNS, dashPods[1])
	first := connectNativeDashboard(t, ctx, firstURL)
	second := connectNativeDashboard(t, ctx, secondURL)
	first.await(t, "applications", "web", "Ready", 2)
	second.await(t, "applications", "web", "Ready", 2)
	if err := pods.Delete(ctx, dashPods[0], metav1.DeleteOptions{GracePeriodSeconds: &zero}); err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for first.scanner.Scan() {
		}
	}()
	select {
	case <-closed:
	case <-time.After(30 * time.Second):
		t.Fatal("deleted dashboard pod did not close its SSE connection")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	scale(3)
	if awaitApp(3) != uid {
		t.Fatal("dashboard failure recreated the app deployment")
	}
	second.await(t, "applications", "web", "Ready", 3)
	// A client reconnects to a different process, without any shared session
	// or database; it must get a complete current snapshot.
	reconnected := connectNativeDashboard(t, ctx, secondURL)
	reconnected.await(t, "applications", "web", "Ready", 3)

	if _, err := deployments.Patch(ctx, operator, types.MergePatchType, fmt.Appendf(nil,
		`{"spec":{"template":{"metadata":{"annotations":{"luncur.dev/ha-test-rollout":"%s"}}}}}`, id), metav1.PatchOptions{}); err != nil {
		t.Fatal(err)
	}
	awaitReplicas(operator)
	awaitLeader(successor)
	scale(1)
	if awaitApp(1) != uid {
		t.Fatal("operator rollout recreated the app deployment")
	}
	reconnected.await(t, "applications", "web", "Ready", 1)

	awaitReplicas(dashboard)
	restoredPods, err := readyPods(dashboard)
	if err != nil || len(restoredPods) != 2 {
		t.Fatalf("expected two restored dashboard replicas: %v, %v", restoredPods, err)
	}
	loadURLs := []string{
		forwardNativeDashboard(t, ctx, cfgPath, systemNS, restoredPods[0]),
		forwardNativeDashboard(t, ctx, cfgPath, systemNS, restoredPods[1]),
	}
	// Ensure both newly selected processes have observed the same initial
	// generation before measuring concurrent snapshot connections.
	for _, url := range loadURLs {
		connectNativeDashboard(t, ctx, url).await(t, "applications", "web", "Ready", 1)
	}
	exerciseNativeDistributedStreams(t, ctx, loadURLs, scale)
	if awaitApp(2) != uid {
		t.Fatal("distributed SSE load recreated the app deployment")
	}
}

// Bind an ephemeral local port to the actual dashboard pod loopback. No
// externally reachable service or test-only production listen flag is needed.
func forwardNativeDashboard(t *testing.T, ctx context.Context, cfgPath, ns, pod string) string {
	t.Helper()
	run, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(run, "kubectl", "--kubeconfig", cfgPath, "-n", ns, "port-forward", "--address=127.0.0.1", "pod/"+pod, ":8080")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	address := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if addr, ok := strings.CutPrefix(scanner.Text(), "Forwarding from "); ok {
				addr, _, _ = strings.Cut(addr, " -> ")
				select {
				case address <- addr:
				default:
				}
			}
		}
		_ = cmd.Wait()
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case addr := <-address:
		return "http://" + addr
	case <-done:
		t.Fatalf("port-forward exited for %s", pod)
	case <-time.After(30 * time.Second):
		t.Fatalf("port-forward not ready for %s", pod)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return ""
}

func connectNativeDashboard(t *testing.T, ctx context.Context, url string) *dashboardStream {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dashboard SSE: %s", resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 4096), 4<<20)
	return &dashboardStream{scanner: sc, rows: make(map[string]dashboardRow)}
}

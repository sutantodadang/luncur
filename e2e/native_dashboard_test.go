//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativedashboard"
	authnv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type dashboardRow struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Phase     string `json:"phase"`
	Available int64  `json:"available"`
	Desired   int64  `json:"desired"`
}
type dashboardStream struct {
	scanner *bufio.Scanner
	rows    map[string]dashboardRow
}

func startDashboard(t *testing.T, ctx context.Context, client dynamic.Interface, namespace string) *dashboardStream {
	t.Helper()
	d, err := nativedashboard.New(client, nativedashboard.Config{Namespace: namespace, MaxClients: 4})
	if err != nil {
		t.Fatal(err)
	}
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); d.Run(run) }()
	server := httptest.NewServer(d.Handler())
	t.Cleanup(func() {
		stop()
		server.Close()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("dashboard watches did not stop")
		}
	})
	readyCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err = wait.PollUntilContextCancel(readyCtx, 250*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/readyz", nil)
		if e != nil {
			return false, e
		}
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			return false, e
		}
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusNoContent, nil
	}); err != nil {
		t.Fatal("dashboard readiness:", err)
	}
	req, err := http.NewRequestWithContext(run, http.MethodGet, server.URL+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dashboard event stream: %s", resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 4096), 4<<20)
	return &dashboardStream{scanner: sc, rows: make(map[string]dashboardRow)}
}

func (s *dashboardStream) await(t *testing.T, kind, name, phase string, replicas int64) {
	t.Helper()
	key := kind + "/" + name
	var eventType string
	for {
		if r := s.rows[key]; r.Phase == phase && r.Desired == replicas && r.Available == replicas {
			return
		}
		if !s.scanner.Scan() {
			t.Fatalf("dashboard stream closed waiting for %s %s %d: %v (last=%+v)", key, phase, replicas, s.scanner.Err(), s.rows[key])
		}
		line := s.scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			eventType = strings.TrimPrefix(line, "event: ")
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := []byte(strings.TrimPrefix(line, "data: "))
		switch eventType {
		case "snapshot":
			var snapshot struct {
				Rows []dashboardRow `json:"rows"`
			}
			if err := json.Unmarshal(data, &snapshot); err != nil {
				t.Fatal(err)
			}
			for _, r := range snapshot.Rows {
				s.rows[r.Kind+"/"+r.Name] = r
			}
		case "upsert":
			var r dashboardRow
			if err := json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			s.rows[r.Kind+"/"+r.Name] = r
		}
	}
}

// The test uses an actual API-server authenticated bearer token rather than
// external OIDC credentials. The gateway integration is separately documented;
// no real issuer or internet-dependent login is required by Kind CI.
func exerciseNativeDashboardTeam(t *testing.T, ctx context.Context, cfg *rest.Config, reader dynamic.Interface, ns string) {
	t.Helper()
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	role := "dashboard-viewer"
	if _, err := kube.RbacV1().Roles(ns).Create(ctx, &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: role},
		Rules: []rbacv1.PolicyRule{
			{APIGroups: []string{"luncur.dev"}, Resources: []string{"applications", "releases"}, Verbs: []string{"get", "list", "watch"}},
			{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"list", "watch"}},
		},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	issue := func(name string) string {
		t.Helper()
		sas := kube.CoreV1().ServiceAccounts(ns)
		if _, err := sas.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		lifetime := int64(600)
		token, err := sas.CreateToken(ctx, name, &authnv1.TokenRequest{Spec: authnv1.TokenRequestSpec{ExpirationSeconds: &lifetime}}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return token.Status.Token
	}
	allowed, denied := issue("dashboard-allowed"), issue("dashboard-denied")
	bindings := kube.RbacV1().RoleBindings(ns)
	if _, err := bindings.Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: role},
		RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: role},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "dashboard-allowed", Namespace: ns}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	d, err := nativedashboard.New(reader, nativedashboard.Config{Namespace: ns, MaxClients: 4})
	if err != nil {
		t.Fatal(err)
	}
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); d.Run(run) }()
	defer func() { stop(); <-done }()
	const host = "dashboard.example.com"
	handler, err := d.TeamMutationHandler("https://"+host, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(handler)
	defer srv.Close()
	request := func(ctx context.Context, path, token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
		if err != nil {
			return nil, err
		}
		req.Host = host
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return srv.Client().Do(req)
	}
	status := func(ctx context.Context, path, token string, want int) (bool, error) {
		resp, err := request(ctx, path, token)
		if err != nil {
			return false, err
		}
		defer resp.Body.Close()
		return resp.StatusCode == want, nil
	}
	if err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 20*time.Second, true, func(ctx context.Context) (bool, error) {
		return status(ctx, "/readyz", "", http.StatusNoContent)
	}); err != nil {
		t.Fatal("team watch readiness:", err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 20*time.Second, true, func(ctx context.Context) (bool, error) {
		return status(ctx, "/", allowed, http.StatusOK)
	}); err != nil {
		t.Fatal("role binding did not grant team access:", err)
	}
	for _, tc := range []struct {
		token string
		want  int
	}{{"", 401}, {denied, 403}} {
		ok, err := status(ctx, "/events", tc.token, tc.want)
		if err != nil || !ok {
			t.Fatalf("unauthorized SSE not rejected: expected %d: %v", tc.want, err)
		}
	}
	streamCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	resp, err := request(streamCtx, "/events", allowed)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("authorized stream %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	stream := &dashboardStream{scanner: scanner, rows: make(map[string]dashboardRow)}
	stream.await(t, "applications", "web", "Ready", 1)
	exerciseTeamMutations(t, ctx, kube, reader, ns, srv, host, allowed, stream)
	if err := bindings.Delete(ctx, role, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 15*time.Second, true, func(ctx context.Context) (bool, error) {
		return status(ctx, "/", allowed, http.StatusForbidden)
	}); err != nil {
		t.Fatal("RBAC revocation did not propagate:", err)
	}
	for scanner.Scan() {
		if scanner.Text() == "event: access-lost" {
			return
		}
	}
	t.Fatalf("live stream did not revoke access: %v", scanner.Err())
}

// The actual Kubernetes API must enforce the user's PATCH permission,
// resourceVersion precondition and CRD admission. The informer reader remains
// an independent client. All fixtures live in the disposable namespace.
func exerciseTeamMutations(t *testing.T, ctx context.Context, kube kubernetes.Interface, reader dynamic.Interface, ns string, srv *httptest.Server, host, token string, stream *dashboardStream) {
	t.Helper()
	const appName = "mutation-probe"
	const role = "dashboard-mutation-writer"
	const image = "nginxinc/nginx-unprivileged:1.28-alpine"
	apps := reader.Resource(native.ApplicationGVR).Namespace(ns)
	app, err := apps.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.Kind,
		"metadata": map[string]any{"name": appName, "namespace": ns},
		"spec":     map[string]any{"kind": "worker", "image": image, "replicas": int64(0)},
	}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 15*time.Second, true, func(ctx context.Context) (bool, error) {
		current, err := apps.Get(ctx, appName, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		phase, _, _ := unstructured.NestedString(current.Object, "status", "phase")
		if phase == "Suspended" {
			app = current
			return true, nil
		}
		return false, nil
	}); err != nil {
		t.Fatal("fixture did not suspend:", err)
	}
	path := "/api/applications/" + appName + "/mutation"
	call := func(ctx context.Context, method, path string, payload map[string]any) (*http.Response, error) {
		var body []byte
		if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, srv.URL+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+token)
		if method == http.MethodPost {
			req.Header.Set("Origin", "https://"+host)
			req.Header.Set("Content-Type", "application/json")
		}
		return srv.Client().Do(req)
	}
	post := func(ctx context.Context, payload map[string]any) (int, error) {
		resp, err := call(ctx, http.MethodPost, path, payload)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		return resp.StatusCode, nil
	}
	// The caller has read access but no write role yet.
	stale := map[string]any{"uid": string(app.GetUID()), "resourceVersion": app.GetResourceVersion(), "action": "scale", "replicas": 1}
	if code, err := post(ctx, stale); code != 403 || err != nil {
		t.Fatalf("read-only user was not denied the actual patch: %d %v", code, err)
	}
	if _, err := kube.RbacV1().Roles(ns).Create(ctx, &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: role},
		Rules:      []rbacv1.PolicyRule{{APIGroups: []string{native.Group}, Resources: []string{"applications"}, ResourceNames: []string{appName}, Verbs: []string{"patch"}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := kube.RbacV1().RoleBindings(ns).Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: role},
		RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: role},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "dashboard-allowed", Namespace: ns}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Explicit per-action fresh read/retry in the test only; the product
	// returns 409 so a human can review and resolve concurrent changes.
	mutate := func(action string, fields map[string]any) map[string]any {
		t.Helper()
		var applied map[string]any
		err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 15*time.Second, true, func(ctx context.Context) (bool, error) {
			resp, err := call(ctx, http.MethodGet, path, nil)
			if err != nil {
				return false, err
			}
			defer resp.Body.Close()
			if resp.StatusCode == 403 {
				return false, nil
			}
			if resp.StatusCode != 200 {
				return false, fmt.Errorf("editor status %d", resp.StatusCode)
			}
			var edit struct {
				UID             string `json:"uid"`
				ResourceVersion string `json:"resourceVersion"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&edit); err != nil {
				return false, err
			}
			payload := map[string]any{"uid": edit.UID, "resourceVersion": edit.ResourceVersion, "action": action}
			for k, v := range fields {
				payload[k] = v
			}
			code, err := post(ctx, payload)
			if err != nil || code == 409 {
				return false, err
			}
			if code != 204 {
				return false, fmt.Errorf("mutation status %d", code)
			}
			applied = payload
			return true, nil
		})
		if err != nil {
			t.Fatal(action, err)
		}
		return applied
	}
	// Actual CRD writes are scoped to named Application and validated by API.
	if _, err := kube.CoreV1().ConfigMaps(ns).Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "mutation-config"}, Data: map[string]string{"SETTING": "test"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	mutate("environment", map[string]any{"configMapRefs": []string{"mutation-config"}, "secretRefs": []string{}})
	for _, name := range []string{"mutation-v1", "mutation-v2"} {
		rel, err := reader.Resource(native.ReleaseGVR).Namespace(ns).Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": native.APIVersion, "kind": native.ReleaseKind,
			"metadata": map[string]any{"namespace": ns, "name": name},
			"spec":     map[string]any{"image": "registry.example.com/probe@sha256:" + strings.Repeat("a", 64)},
		}}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		mutate("release", map[string]any{"release": map[string]string{"name": name, "uid": string(rel.GetUID())}})
	}
	oldRelease, err := reader.Resource(native.ReleaseGVR).Namespace(ns).Get(ctx, "mutation-v1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mutate("release", map[string]any{"release": map[string]string{"name": oldRelease.GetName(), "uid": string(oldRelease.GetUID())}})
	mutate("image", map[string]any{"image": image})
	previous := mutate("scale", map[string]any{"replicas": 1})
	if status, err := post(ctx, previous); status != 409 || err != nil {
		t.Fatalf("stale editor write accepted: %d %v", status, err)
	}
	current, err := apps.Get(ctx, appName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	refs, _, _ := unstructured.NestedStringSlice(current.Object, "spec", "configMapRefs")
	gotImage, _, _ := unstructured.NestedString(current.Object, "spec", "image")
	_, hasRelease, _ := unstructured.NestedFieldNoCopy(current.Object, "spec", "releaseRef")
	if gotImage != image || hasRelease || len(refs) != 1 || refs[0] != "mutation-config" {
		t.Fatalf("application desired state not preserved: image=%q release=%v refs=%v", gotImage, hasRelease, refs)
	}
	stream.await(t, "applications", appName, "Ready", 1)
	stream.await(t, "deployments", "native-"+appName, "Ready", 1)
}

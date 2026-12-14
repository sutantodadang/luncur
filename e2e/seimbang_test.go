//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/client"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/secret"
	"github.com/sutantodadang/luncur/internal/server"
	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/up"
)

func TestSeimbangGatewayDeployAndKeepInternalAppPrivate(t *testing.T) {
	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		t.Skip("KUBECONFIG not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	kc, err := kube.New(kubeconfig)
	if err != nil {
		t.Fatalf("kube client: %v", err)
	}
	if err := up.EnsureGatewayAPICRDs(up.ExecRunner{}, kubeconfig); err != nil {
		t.Fatalf("install Gateway API CRDs: %v", err)
	}
	var namespaces []render.Object
	for _, name := range []string{"luncur-system", "seimbang-system"} {
		namespaces = append(namespaces, render.Object{Kind: "Namespace", JSON: []byte(fmt.Sprintf(`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":%q}}`, name))})
	}
	if err := kc.Apply(ctx, "", namespaces); err != nil {
		t.Fatalf("create Luncur and Seimbang namespaces: %v", err)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("helm", "uninstall", "seimbang", "--namespace", "seimbang-system", "--kubeconfig", kubeconfig).CombinedOutput(); err != nil {
			t.Logf("uninstall Seimbang chart: %v: %s", err, out)
		}
		if out, err := exec.Command("kubectl", "--kubeconfig", kubeconfig, "delete", "namespace", "seimbang-system", "luncur-system", "--wait=false").CombinedOutput(); err != nil {
			t.Logf("delete test namespaces: %v: %s", err, out)
		}
	})
	fallback, err := up.SeimbangFallbackTLSObject()
	if err != nil {
		t.Fatalf("create fallback certificate: %v", err)
	}
	if err := kc.Apply(ctx, "seimbang-system", []render.Object{fallback}); err != nil {
		t.Fatalf("apply fallback certificate: %v", err)
	}
	if err := up.InstallSeimbangGateway(up.ExecRunner{}, up.SeimbangDefaultChart, kubeconfig, "127.0.0.1", up.SeimbangDefaultProxyImage, up.SeimbangDefaultControllerImage); err != nil {
		t.Fatalf("install Seimbang Gateway: %v", err)
	}
	portForwardURL, stopPortForward := startSeimbangPortForward(t, kubeconfig)
	t.Cleanup(stopPortForward)

	st, err := store.Open(filepath.Join(t.TempDir(), "seimbang-e2e.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateUser("seimbang-e2e@luncur.test", "pw123456789", "admin"); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	if err := st.SetSetting("gateway_provider", "seimbang"); err != nil {
		t.Fatalf("select Seimbang gateway: %v", err)
	}
	sealer, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatalf("create sealer: %v", err)
	}
	srv := server.New(server.Deps{Store: st, Sealer: sealer, Kube: kc, ExternalIP: "127.0.0.1"})
	httpServer := &http.Server{Addr: "127.0.0.1:0", Handler: srv}
	listener, err := net.Listen("tcp", httpServer.Addr)
	if err != nil {
		t.Fatalf("listen for Luncur API: %v", err)
	}
	go func() { _ = httpServer.Serve(listener) }()
	t.Cleanup(func() { _ = httpServer.Close() })

	api := client.New("http://"+listener.Addr().String(), "")
	token, err := api.Login("seimbang-e2e@luncur.test", "pw123456789")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	api = client.New("http://"+listener.Addr().String(), token)
	const project = "seimbang-e2e"
	projectInfo, err := api.CreateProject(project)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	t.Cleanup(func() {
		if err := api.DeleteProject(project); err != nil {
			t.Errorf("delete project: %v", err)
		}
	})

	publicApp := deployE2EImage(t, api, project, "public", false)
	if err := kc.WaitHTTPRoute(ctx, projectInfo.Namespace, publicApp.Name, 500*time.Millisecond); err != nil {
		t.Fatalf("wait for Seimbang HTTPRoute: %v", err)
	}
	publicURL, err := url.Parse(publicApp.URL)
	if err != nil || publicURL.Host == "" {
		t.Fatalf("parse public app URL %q: %v", publicApp.URL, err)
	}
	assertGatewayResponse(t, portForwardURL, publicURL.Host, http.StatusOK, "Welcome to nginx")

	internalApp := deployE2EImage(t, api, project, "internal", true)
	if !internalApp.Internal {
		t.Fatal("internal app was not marked internal")
	}
	assertGatewayResponse(t, portForwardURL, "internal.127-0-0-1.sslip.io", http.StatusNotFound, "")
}

func deployE2EImage(t *testing.T, api *client.Client, project, name string, internal bool) client.AppInfo {
	t.Helper()
	app, err := api.CreateApp(project, name, 80, "web", "", "", internal, 0)
	if err != nil {
		t.Fatalf("create %s app: %v", name, err)
	}
	deploy, err := api.Deploy(project, name, "nginx:alpine")
	if err != nil {
		t.Fatalf("deploy %s: %v", name, err)
	}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		metrics, err := api.AppMetrics(project, name)
		if err == nil && metrics.ReadyReplicas >= 1 {
			break
		}
		time.Sleep(3 * time.Second)
	}
	for time.Now().Before(deadline) {
		result, err := api.GetDeploy(project, name, deploy.DeploymentID)
		if err == nil {
			switch result.Status {
			case "live":
				return app
			case "failed":
				t.Fatalf("deploy %s failed: %s", name, result.FailReason)
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("deploy %s did not become live", name)
	return client.AppInfo{}
}

func assertGatewayResponse(t *testing.T, baseURL, hostname string, wantStatus int, wantBody string) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	last := "no response"
	for time.Now().Before(deadline) {
		request, err := http.NewRequest(http.MethodGet, baseURL+"/", nil)
		if err != nil {
			t.Fatalf("create gateway request: %v", err)
		}
		request.Host = hostname
		response, err := client.Do(request)
		if err != nil {
			last = err.Error()
		} else {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, 64*1024))
			_ = response.Body.Close()
			if readErr != nil {
				last = readErr.Error()
			} else if response.StatusCode == wantStatus && (wantBody == "" || strings.Contains(string(body), wantBody)) {
				return
			} else {
				last = fmt.Sprintf("status=%d body=%q", response.StatusCode, string(body))
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("Seimbang response for %s did not reach status %d/body %q: %s", hostname, wantStatus, wantBody, last)
}

func startSeimbangPortForward(t *testing.T, kubeconfig string) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port for Gateway port-forward: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", kubeconfig, "--namespace", "seimbang-system", "port-forward", "--address=127.0.0.1", "svc/seimbang-seimbang", fmt.Sprintf("%d:80", port))
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start kubectl port-forward: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 250*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return fmt.Sprintf("http://127.0.0.1:%d", port), func() {
				cancel()
				<-done
			}
		}
		select {
		case err := <-done:
			t.Fatalf("kubectl port-forward exited: %v: %s", err, output.String())
		case <-time.After(200 * time.Millisecond):
		}
	}
	cancel()
	<-done
	t.Fatalf("kubectl port-forward did not listen: %s", output.String())
	return "", func() {}
}

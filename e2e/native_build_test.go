//go:build e2e

package e2e

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativebuild"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"
)

func TestNativeBuildJobRoundTrip(t *testing.T) {
	image := os.Getenv("LUNCUR_NATIVE_BUILD_TEST_IMAGE")
	if os.Getenv("KUBECONFIG") == "" || image == "" {
		t.Skip("disposable cluster and loaded build fixture required")
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	crds := client.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"})
	raw, err := os.ReadFile("../deploy/native-build/build-crd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var crd unstructured.Unstructured
	if err = yaml.Unmarshal(raw, &crd.Object); err != nil {
		t.Fatal(err)
	}
	if _, err = crds.Create(ctx, &crd, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		_ = crds.Delete(cleanup, crd.GetName(), metav1.DeleteOptions{})
	})
	ns := "build-e2e-" + string(uuid.NewUUID())[:8]
	namespaces := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"})
	if _, err = namespaces.Create(ctx, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns, "labels": map[string]any{"pod-security.kubernetes.io/enforce": "restricted"}}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		_ = namespaces.Delete(cleanup, ns, metav1.DeleteOptions{})
	})
	sa := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "serviceaccounts"}).Namespace(ns)
	if _, err = sa.Create(ctx, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": "luncur-native-build-job", "namespace": ns}, "automountServiceAccountToken": false}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	secrets := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace(ns)
	if _, err = secrets.Create(ctx, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "fixture-tls", "namespace": ns}, "stringData": map[string]any{"ca.pem": "fixture", "cert.pem": "fixture", "key.pem": "fixture"}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	builds := client.Resource(nativebuild.BuildGVR).Namespace(ns)
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		_, err := builds.List(ctx, metav1.ListOptions{})
		return err == nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	start := func() func() {
		t.Helper()
		c, e := nativebuild.New(client, nativebuild.Config{Namespace: ns, RunnerImage: image, BuildkitAddress: "tcp://fixture.invalid:1234", GitHost: "github.com", RepositoryPrefix: "registry.example.invalid/team", TLSSecret: "fixture-tls", Workers: 2})
		if e != nil {
			t.Fatal(e)
		}
		runCtx, halt := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- c.Run(runCtx) }()
		return func() {
			halt()
			select {
			case e := <-done:
				if e != nil {
					t.Error(e)
				}
			case <-time.After(10 * time.Second):
				t.Error("build controller did not stop")
			}
		}
	}
	stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	jobs := client.Resource(schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}).Namespace(ns)
	submit := nativebuild.SubmitOptions{Namespace: ns, GitHost: "github.com", Spec: nativebuild.Spec{
		GitURL: "https://github.com/example/demo", Commit: strings.Repeat("b", 40), Repository: "good", TimeoutSeconds: 120,
	}}
	preview, err := nativebuild.SubmitBuild(ctx, client, submit)
	if err != nil || !preview.DryRun {
		t.Fatalf("Build submit dry-run: %+v, %v", preview, err)
	}
	if _, err := builds.Get(ctx, preview.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("dry-run persisted Build: %v", err)
	}
	submit.Apply = true
	good, err := nativebuild.SubmitBuild(ctx, client, submit)
	if err != nil || good.DryRun || good.Existing || good.Name != preview.Name || good.UID == "" {
		t.Fatalf("Build submit: %+v, %v", good, err)
	}
	duplicate, err := nativebuild.SubmitBuild(ctx, client, submit)
	if err != nil || !duplicate.Existing || duplicate.UID != good.UID {
		t.Fatalf("duplicate delivery changed Build: %+v, %v", duplicate, err)
	}
	for _, name := range []string{"good", "fail", "bad"} {
		b := &unstructured.Unstructured{Object: map[string]any{"apiVersion": native.APIVersion, "kind": nativebuild.Kind, "metadata": map[string]any{"name": name, "namespace": ns}, "spec": map[string]any{"gitURL": "https://github.com/example/demo", "commit": strings.Repeat("b", 40), "repository": name, "timeoutSeconds": int64(120)}}}
		if name == "good" {
			created, e := builds.Get(ctx, good.Name, metav1.GetOptions{})
			if e != nil {
				t.Fatal(e)
			}
			changed := created.DeepCopy()
			if e = unstructured.SetNestedField(changed.Object, strings.Repeat("c", 40), "spec", "commit"); e != nil {
				t.Fatal(e)
			}
			if _, e = builds.Update(ctx, changed, metav1.UpdateOptions{}); !apierrors.IsInvalid(e) && !apierrors.IsConflict(e) {
				t.Fatalf("immutable spec update: %v", e)
			}
		} else {
			if _, err := builds.Create(ctx, b, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct{ name, phase, reason string }{{"good", "Succeeded", "ImagePublished"}, {"fail", "Failed", "JobFailed"}, {"bad", "Failed", "ResultUnavailable"}} {
		var jobName string
		buildName := tc.name
		if tc.name == "good" {
			buildName = good.Name
		}
		if err = wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
			b, e := builds.Get(ctx, buildName, metav1.GetOptions{})
			if e != nil {
				return false, e
			}
			phase, _, _ := unstructured.NestedString(b.Object, "status", "phase")
			if phase != "Succeeded" && phase != "Failed" {
				return false, nil
			}
			reason, _, _ := unstructured.NestedString(b.Object, "status", "reason")
			if phase != tc.phase || reason != tc.reason {
				t.Fatalf("%s: phase=%s reason=%s", tc.name, phase, reason)
			}
			result, _, _ := unstructured.NestedString(b.Object, "status", "image")
			if tc.name == "good" && result != "registry.example.invalid/team/good@sha256:"+strings.Repeat("a", 64) {
				t.Fatalf("wrong digest: %s", result)
			}
			if tc.name != "good" && result != "" {
				t.Fatalf("failed build published %s", result)
			}
			jobName, _, _ = unstructured.NestedString(b.Object, "status", "jobName")
			j, e := jobs.Get(ctx, jobName, metav1.GetOptions{})
			if e != nil {
				return false, e
			}
			ttl, found, _ := unstructured.NestedInt64(j.Object, "spec", "ttlSecondsAfterFinished")
			return found && ttl == 3600, nil
		}); err != nil {
			t.Fatal(err)
		}
		if tc.name == "good" {
			// A restart after Job deletion must not re-run a completed Build.
			stop()
			stop = nil
			if err = jobs.Delete(ctx, jobName, metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
			stop = start()
		}
	}
	// Wait for the deleted Job to disappear; a new one must not appear.
	if err = wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		js, e := jobs.List(ctx, metav1.ListOptions{})
		if e != nil {
			return false, e
		}
		return len(js.Items) == 2, nil
	}); err != nil {
		t.Fatal(err)
	}
}

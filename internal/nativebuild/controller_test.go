package nativebuild

import (
	"context"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

var testDigest = "sha256:" + strings.Repeat("a", 64)

func testConfig() Config {
	return Config{Namespace: "builds", RunnerImage: "builder:v1", BuildkitAddress: "tcp://builder.example.com:1234", GitHost: "github.com", RepositoryPrefix: "registry.example.com/team", TLSSecret: "tls", RegistrySecret: "registry", Workers: 2}
}
func testBuild() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": Kind,
		"metadata": map[string]any{"name": "demo", "namespace": "builds", "uid": "build-uid", "generation": int64(1), "resourceVersion": "1"},
		"spec":     map[string]any{"gitURL": "https://github.com/org/repo.git", "commit": strings.Repeat("b", 40), "repository": "demo"},
	}}
}
func newTestController(t *testing.T, objs ...runtime.Object) (*Controller, *fake.FakeDynamicClient) {
	t.Helper()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{BuildGVR: "BuildList", jobGVR: "JobList", podGVR: "PodList", native.ReleaseGVR: "ReleaseList"}, objs...)
	client.PrependReactor("create", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
		j := action.(ktesting.CreateAction).GetObject().(*unstructured.Unstructured)
		j.SetUID(types.UID("job-uid"))
		j.SetResourceVersion("2")
		return false, nil, nil
	})
	c, err := New(client, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.queue.ShutDown)
	return c, client
}
func getBuild(t *testing.T, c *Controller) *unstructured.Unstructured {
	t.Helper()
	b, err := c.resource(BuildGVR).Get(context.Background(), "demo", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func getJob(t *testing.T, c *Controller) *unstructured.Unstructured {
	t.Helper()
	j, err := c.resource(jobGVR).Get(context.Background(), jobName(testBuild()), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return j
}
func reconcile(t *testing.T, c *Controller) {
	t.Helper()
	if err := c.reconcile(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
}
func completeJob(t *testing.T, c *Controller, j *unstructured.Unstructured, condition string) {
	t.Helper()
	if err := unstructured.SetNestedSlice(j.Object, []any{map[string]any{"type": condition, "status": "True"}}, "status", "conditions"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.resource(jobGVR).UpdateStatus(context.Background(), j, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}
func resultPod(j *unstructured.Unstructured, uid, message string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "result", "namespace": "builds", "labels": map[string]any{"batch.kubernetes.io/controller-uid": string(j.GetUID())}, "ownerReferences": []any{map[string]any{"apiVersion": "batch/v1", "kind": "Job", "name": j.GetName(), "uid": uid, "controller": true}}},
		"status":   map[string]any{"phase": "Succeeded", "containerStatuses": []any{map[string]any{"name": runnerName, "state": map[string]any{"terminated": map[string]any{"exitCode": int64(0), "message": message}}}}},
	}}
}
func TestBuildLifecycleAndRelease(t *testing.T) {
	ctx := context.Background()
	c, client := newTestController(t, testBuild())
	reconcile(t, c)
	b := getBuild(t, c)
	s := readState(b)
	if s.phase != "Running" || s.jobUID != "job-uid" || s.repository != "registry.example.com/team/demo" {
		t.Fatalf("unexpected status: %+v", s)
	}
	if _, err := PublishRelease(ctx, client, "builds", "demo", "apps", "release"); err == nil {
		t.Fatal("published running build")
	}
	j := getJob(t, c)
	if !ownedJob(j, b) {
		t.Fatal("missing owner")
	}
	if _, exists, _ := unstructured.NestedInt64(j.Object, "spec", "ttlSecondsAfterFinished"); exists {
		t.Fatal("TTL set before terminal result")
	}
	if token, _, _ := unstructured.NestedBool(j.Object, "spec", "template", "spec", "automountServiceAccountToken"); token {
		t.Fatal("API token enabled")
	}
	containers, _, _ := unstructured.NestedSlice(j.Object, "spec", "template", "spec", "containers")
	container := containers[0].(map[string]any)
	ro, _, _ := unstructured.NestedBool(container, "securityContext", "readOnlyRootFilesystem")
	priv, _, _ := unstructured.NestedBool(container, "securityContext", "allowPrivilegeEscalation")
	if !ro || priv {
		t.Fatal("unsafe runner")
	}
	if _, err := c.resource(podGVR).Create(ctx, resultPod(j, string(j.GetUID()), testDigest+"\n"), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	completeJob(t, c, j, "Complete")
	// Configuration may change during failover. Use the persisted repository.
	c.cfg.RepositoryPrefix = "registry.example.com/new"
	client.ClearActions()
	reconcile(t, c)
	s = readState(getBuild(t, c))
	if s.phase != "Succeeded" || s.image != "registry.example.com/team/demo@"+testDigest {
		t.Fatalf("unexpected terminal result: %+v", s)
	}
	updated, patched := false, false
	for _, a := range client.Actions() {
		if a.Matches("update", "builds") && a.GetSubresource() == "status" {
			updated = true
		}
		if a.Matches("patch", "jobs") {
			if !updated {
				t.Fatal("TTL written before status")
			}
			patched = true
		}
	}
	if !updated || !patched {
		t.Fatal("missing status or cleanup")
	}
	r, err := PublishRelease(ctx, client, "builds", "demo", "apps", "release")
	if err != nil {
		t.Fatal(err)
	}
	image, _, _ := unstructured.NestedString(r.Object, "spec", "image")
	if image != s.image {
		t.Fatal(image)
	}
	if _, err = PublishRelease(ctx, client, "builds", "demo", "apps", "release"); err == nil {
		t.Fatal("overwrote release")
	}
	if err = c.resource(jobGVR).Delete(ctx, j.GetName(), metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	client.ClearActions()
	reconcile(t, c)
	for _, a := range client.Actions() {
		if a.Matches("create", "jobs") {
			t.Fatal("restarted terminal build")
		}
	}
}

func TestBuildFailsClosed(t *testing.T) {
	for _, tc := range []struct{ name, condition, uid, msg, reason string }{
		{"failed-job", "Failed", "job-uid", testDigest, "JobFailed"},
		{"foreign-pod", "Complete", "foreign", testDigest, "ResultUnavailable"},
		{"invalid-digest", "Complete", "job-uid", "mutable:latest", "ResultUnavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newTestController(t, testBuild())
			reconcile(t, c)
			j := getJob(t, c)
			if _, err := c.resource(podGVR).Create(context.Background(), resultPod(j, tc.uid, tc.msg), metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			completeJob(t, c, j, tc.condition)
			reconcile(t, c)
			s := readState(getBuild(t, c))
			if s.phase != "Failed" || s.reason != tc.reason || s.image != "" {
				t.Fatalf("%+v", s)
			}
		})
	}
	t.Run("interrupted-start", func(t *testing.T) {
		b := testBuild()
		if err := unstructured.SetNestedMap(b.Object, map[string]any{"phase": "Starting", "jobName": jobName(b), "repository": "registry.example.com/team/demo"}, "status"); err != nil {
			t.Fatal(err)
		}
		c, client := newTestController(t, b)
		reconcile(t, c)
		if s := readState(getBuild(t, c)); s.reason != "JobLost" {
			t.Fatalf("%+v", s)
		}
		for _, a := range client.Actions() {
			if a.Matches("create", "jobs") {
				t.Fatal("recreated interrupted job")
			}
		}
	})
	t.Run("foreign-job", func(t *testing.T) {
		b := testBuild()
		spec, err := decodeSpec(b, "github.com")
		if err != nil {
			t.Fatal(err)
		}
		j, err := renderJob(testConfig(), b, spec)
		if err != nil {
			t.Fatal(err)
		}
		j.SetUID("foreign")
		j.SetOwnerReferences(nil)
		c, client := newTestController(t, b, j)
		reconcile(t, c)
		if s := readState(getBuild(t, c)); s.reason != "JobCollision" {
			t.Fatalf("%+v", s)
		}
		for _, a := range client.Actions() {
			if a.Matches("patch", "jobs") || a.Matches("create", "jobs") {
				t.Fatal("touched foreign job")
			}
		}
	})
}

func TestSpecValidation(t *testing.T) {
	for key, values := range map[string][]string{
		"gitURL":     {"https://evil.example/org/repo", "https://user@github.com/org/repo", "https://github.com/a/../b", "https://github.com/org/repo?token=x", "https://github.com/org/repo#"},
		"commit":     {"main", "abc"},
		"context":    {"../outside", "/etc", "x/../y", "x//y"},
		"repository": {"team/app", "app:latest", "Upper"},
	} {
		for _, value := range values {
			b := testBuild()
			if err := unstructured.SetNestedField(b.Object, value, "spec", key); err != nil {
				t.Fatal(err)
			}
			if _, err := decodeSpec(b, "github.com"); err == nil {
				t.Errorf("accepted %s=%s", key, value)
			}
		}
	}
	if s, err := decodeSpec(testBuild(), "github.com"); err != nil || s.Context != "." || s.TimeoutSeconds != 900 {
		t.Fatalf("%+v %v", s, err)
	}
	cfg := testConfig()
	cfg.BuildkitAddress = "unix:///var/run/docker.sock"
	if err := cfg.Validate(); err == nil {
		t.Fatal("accepted local socket")
	}
}

package nativebuild

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/native"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestNativeBuildControllerMetrics(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{BuildGVR: "BuildList", jobGVR: "JobList", podGVR: "PodList", native.ReleaseGVR: "ReleaseList"}, testBuild())
	client.PrependReactor("create", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
		j := action.(ktesting.CreateAction).GetObject().(*unstructured.Unstructured)
		j.SetUID(types.UID("job-uid"))
		j.SetResourceVersion("2")
		return false, nil, nil
	})
	reg := metrics.NewRegistry()
	c, err := NewWithMetrics(client, testConfig(), reg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.queue.ShutDown()
	c.queue.Add("demo")
	if !c.process(ctx) {
		t.Fatal("process stopped")
	}
	j := getJob(t, c)
	if _, err := c.resource(podGVR).Create(ctx, resultPod(j, string(j.GetUID()), testDigest+"\n"), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	completeJob(t, c, j, "Complete")
	c.queue.Add("demo")
	if !c.process(ctx) {
		t.Fatal("second process stopped")
	}
	rec := httptest.NewRecorder()
	c.Metrics().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics status %d", rec.Code)
	}
	text := rec.Body.String()
	for _, want := range []string{
		`luncur_reconcile_total{controller="build",result="success"} 2`,
		`luncur_builds_total{result="succeeded"} 1`,
		`luncur_build_duration_seconds_count 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

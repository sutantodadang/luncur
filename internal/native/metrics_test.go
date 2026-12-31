package native

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/metrics"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

func nativeMetricsText(t *testing.T, c *Controller) string {
	t.Helper()
	rec := httptest.NewRecorder()
	c.Metrics().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics status %d", rec.Code)
	}
	return rec.Body.String()
}

func TestNativeControllerMetrics(t *testing.T) {
	ctx := context.Background()
	app := testApp()
	client := testClient(app)
	reg := metrics.NewRegistry()
	c, err := NewWithMetrics(client, "test-apps", false, 1, reg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.queue.ShutDown()

	c.queue.Add("demo")
	if !c.process(ctx) {
		t.Fatal("process stopped")
	}
	text := nativeMetricsText(t, c)
	for _, want := range []string{
		`luncur_reconcile_total{controller="operator",result="success"} 1`,
		`luncur_reconcile_duration_seconds_count{controller="operator"} 1`,
		`luncur_workqueue_process_duration_seconds_count{controller="operator"} 1`,
		`luncur_workqueue_depth{controller="operator"} 0`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}

	dep := get(t, c, deploymentGVR, childName(app))
	dep.SetGeneration(1)
	dep.Object["status"] = map[string]any{"observedGeneration": int64(1), "replicas": int64(2), "updatedReplicas": int64(2), "availableReplicas": int64(2)}
	if _, err := c.resource(deploymentGVR).Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	client.PrependReactor("patch", "*", func(action ktesting.Action) (bool, runtime.Object, error) {
		a := action.(ktesting.PatchAction)
		obj, err := client.Tracker().Get(a.GetResource(), a.GetNamespace(), a.GetName())
		return true, obj, err
	})
	c.queue.Add("demo")
	if !c.process(ctx) {
		t.Fatal("second process stopped")
	}
	text = nativeMetricsText(t, c)
	for _, want := range []string{
		`luncur_deployments_total{result="succeeded"} 1`,
		`luncur_deployment_duration_seconds_count 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

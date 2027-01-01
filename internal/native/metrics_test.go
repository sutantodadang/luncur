package native

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/metrics"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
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

// Historical UIDs must not accumulate forever in a long-running control plane.
// Same-name recreation and tombstones must both release obsolete metric state.
func TestNativeRolloutRetention(t *testing.T) {
	ctx := context.Background()
	app := testApp()
	oldUID := app.GetUID()
	client := testClient(app)
	c := testController(t, client, false)
	defer c.queue.ShutDown()
	c.observeDeployment(app, "Progressing")
	if len(c.rollouts) != 1 {
		t.Fatal("initial rollout not tracked")
	}
	app.SetUID(types.UID("replacement"))
	c.observeDeployment(app, "Progressing")
	if len(c.rollouts) != 1 || c.rollouts[app.GetName()].uid != "replacement" {
		t.Fatalf("same-name replacement leaked rollout: %+v", c.rollouts)
	}
	// A stale deletion tombstone is just a queued reconciliation. A new
	// live object of the same name still wins over the obsolete UID.
	tomb := app.DeepCopy()
	tomb.SetUID(oldUID)
	if _, err := c.resource(ApplicationGVR).Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	c.enqueueApp(cache.DeletedFinalStateUnknown{Key: app.GetNamespace() + "/" + app.GetName(), Obj: tomb})
	if !c.process(ctx) || len(c.rollouts) != 1 || c.rollouts[app.GetName()].uid != "replacement" {
		t.Fatal("obsolete tombstone removed live rollout state")
	}
	if err := c.resource(ApplicationGVR).Delete(ctx, app.GetName(), metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	c.enqueueApp(cache.DeletedFinalStateUnknown{Key: app.GetNamespace() + "/" + app.GetName(), Obj: app})
	if !c.process(ctx) || len(c.rollouts) != 0 {
		t.Fatalf("deleted rollout retained: %+v", c.rollouts)
	}
}

func TestNativeRolloutChurnBounded(t *testing.T) {
	ctx := context.Background()
	c := testController(t, testClient(), false)
	defer c.queue.ShutDown()
	for i := range 1000 {
		app := testApp()
		app.SetName(fmt.Sprintf("app-%d", i))
		app.SetUID(types.UID(fmt.Sprintf("uid-%d", i)))
		c.observeDeployment(app, "Progressing")
		c.enqueueApp(cache.DeletedFinalStateUnknown{Key: app.GetNamespace() + "/" + app.GetName(), Obj: app})
		if !c.process(ctx) || len(c.rollouts) != 0 {
			t.Fatalf("rollout leak after deletion %d: %d", i, len(c.rollouts))
		}
	}
}

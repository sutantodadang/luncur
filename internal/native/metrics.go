package native

import (
	"net/http"
	"time"

	"github.com/sutantodadang/luncur/internal/metrics"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type rolloutState struct {
	gen     int64
	start   time.Time
	outcome string
}

// initMetrics registers controller metric families on the shared registry.
func (c *Controller) initMetrics(reg *metrics.Registry) {
	c.reg = reg
	c.m = metrics.NewControllerMetrics(reg, "operator")
	c.rollouts = make(map[string]rolloutState)
}

// Metrics exposes this controller's Prometheus text endpoint.
func (c *Controller) Metrics() http.Handler { return c.reg.Handler() }

// observeDeployment records rollout duration and outcomes once per Application
// generation. An operator restart that first observes an already-terminal
// status does not emit a fabricated zero-duration sample.
func (c *Controller) observeDeployment(app *unstructured.Unstructured, phase string) {
	if c.m == nil {
		return
	}
	gen := app.GetGeneration()
	if gen <= 0 {
		return
	}
	uid := string(app.GetUID())
	if uid == "" {
		uid = app.GetNamespace() + "/" + app.GetName()
	}
	oldPhase := stringField(app.Object, "status", "phase")
	oldGen := integer(app.Object, "status", "observedGeneration")
	terminal := phase == "Ready" || phase == "Failed"
	now := time.Now()

	var result string
	var duration time.Duration
	record := false
	c.mu.Lock()
	r, ok := c.rollouts[uid]
	if !ok || r.gen != gen {
		if terminal && oldGen == gen && oldPhase == phase {
			c.rollouts[uid] = rolloutState{gen: gen, outcome: phase}
			c.mu.Unlock()
			return
		}
		r = rolloutState{gen: gen, start: now}
		c.rollouts[uid] = r
	}
	if terminal && r.outcome == "" && !(oldGen == gen && oldPhase == phase) {
		result = "succeeded"
		if phase == "Failed" {
			result = "failed"
		}
		duration = now.Sub(r.start)
		record = true
		r.outcome = phase
		c.rollouts[uid] = r
	}
	c.mu.Unlock()
	if record {
		c.m.Deployment(result, duration)
	}
}

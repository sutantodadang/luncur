package nativebuild

import (
	"net/http"

	"github.com/sutantodadang/luncur/internal/metrics"
)

func (c *Controller) initMetrics(reg *metrics.Registry) {
	c.reg = reg
	c.m = metrics.NewControllerMetrics(reg, "build")
}

// Metrics exposes this controller's Prometheus text endpoint.
func (c *Controller) Metrics() http.Handler { return c.reg.Handler() }

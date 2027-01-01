package metrics

import (
	"time"
)

// ControllerMetrics bundles the bounded metrics shared by the native
// controllers. The controller label is a fixed component name, never a
// namespace or resource name.
type ControllerMetrics struct {
	controller         string
	reconcileTotal     *CounterVec
	reconcileDuration  *HistogramVec
	workqueueDepth     *GaugeVec
	workqueueProcess   *HistogramVec
	informerSynced     *GaugeVec
	informerSync       *HistogramVec
	watchErrors        *CounterVec
	deployments        *CounterVec
	deploymentDuration *Histogram
	builds             *CounterVec
	buildDuration      *Histogram
}

// NewControllerMetrics registers the controller metric families once.
func NewControllerMetrics(reg *Registry, controller string) *ControllerMetrics {
	return &ControllerMetrics{
		controller:         controller,
		reconcileTotal:     reg.CounterVec("luncur_reconcile_total", "Reconciliation outcomes by controller.", "controller", "result"),
		reconcileDuration:  reg.HistogramVec("luncur_reconcile_duration_seconds", "Reconciliation duration by controller.", nil, "controller"),
		workqueueDepth:     reg.GaugeVec("luncur_workqueue_depth", "Items waiting in the controller work queue.", "controller"),
		workqueueProcess:   reg.HistogramVec("luncur_workqueue_process_duration_seconds", "Time to process one work queue item.", nil, "controller"),
		informerSynced:     reg.GaugeVec("luncur_informer_synced", "Whether the controller informer cache completed initial sync (1 yes, 0 no).", "controller"),
		informerSync:       reg.HistogramVec("luncur_informer_sync_duration_seconds", "Time to complete initial informer cache sync.", nil, "controller"),
		watchErrors:        reg.CounterVec("luncur_watch_errors_total", "Informer watch errors by controller.", "controller"),
		deployments:        reg.CounterVec("luncur_deployments_total", "Application rollout outcomes by result.", "result"),
		deploymentDuration: reg.Histogram("luncur_deployment_duration_seconds", "Time from observing a new Application generation to a terminal rollout state.", []float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600}),
		builds:             reg.CounterVec("luncur_builds_total", "Build outcomes by result.", "result"),
		buildDuration:      reg.Histogram("luncur_build_duration_seconds", "Time from Build creation to a terminal outcome.", []float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600}),
	}
}

func (m *ControllerMetrics) Reconcile(result string, d time.Duration) {
	m.reconcileTotal.With(m.controller, result).Inc()
	m.reconcileDuration.With(m.controller).Observe(d.Seconds())
}

func (m *ControllerMetrics) WorkqueueProcess(d time.Duration) {
	m.workqueueProcess.With(m.controller).Observe(d.Seconds())
}

func (m *ControllerMetrics) SetQueueDepth(n int) { m.workqueueDepth.With(m.controller).Set(float64(n)) }

func (m *ControllerMetrics) InformerSynced(d time.Duration) {
	m.informerSynced.With(m.controller).Set(1)
	m.informerSync.With(m.controller).Observe(d.Seconds())
}

func (m *ControllerMetrics) WatchError() { m.watchErrors.With(m.controller).Inc() }

func (m *ControllerMetrics) Deployment(result string, d time.Duration) {
	m.deployments.With(result).Inc()
	m.deploymentDuration.Observe(d.Seconds())
}

func (m *ControllerMetrics) Build(result string, d time.Duration) {
	m.builds.With(result).Inc()
	m.buildDuration.Observe(d.Seconds())
}

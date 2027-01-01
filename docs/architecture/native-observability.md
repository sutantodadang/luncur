# Native runtime observability (experimental)

The native operator and optional Build controller expose Prometheus
text-format metrics without a database, agent sidecar or mandatory Prometheus
Operator. Metrics are opt-in on an explicit listen address so the default
local setup, legacy server and existing installations do not open new ports.

```sh
luncur operator --namespace luncur-apps --metrics-address=:9090
luncur build-operator --namespace luncur-builds ... --metrics-address=:9090
# Scrape http://<address>/metrics
```

`--metrics-address` defaults to empty (disabled). The sample Kubernetes
manifests enable `:9090` on the named `metrics` container port and add
`prometheus.io/*` scrape annotations. The metrics listener is read-only,
unauthenticated and separate; bind it to a trusted interface or restrict it
with NetworkPolicy. It exposes counts and timings only: label values are
fixed enums (controller, result), never application names, namespaces, users,
URLs, image references or request paths.

## Metrics

Both components expose Go runtime and process metrics:
`go_goroutines`, `go_memstats_alloc_bytes`, `go_memstats_sys_bytes`,
`go_memstats_heap_inuse_bytes`, `process_start_time_seconds`, and on Linux
`process_resident_memory_bytes` and `process_cpu_seconds_total`.

| Metric | Component | Meaning |
| --- | --- | --- |
| `luncur_kubernetes_api_requests_total{method,result}` | all | Kubernetes API requests; `result` is `success`, `throttled` (429), `client_error`, `server_error` or `error`. |
| `luncur_kubernetes_api_request_duration_seconds{method}` | all | Non-watch Kubernetes API request duration (watches are counted but excluded from latency). |
| `luncur_reconcile_total{controller,result}` | operator, build | Reconciliation outcomes (`success`, `requeue`, `error`). |
| `luncur_reconcile_duration_seconds{controller}` | operator, build | Reconciliation duration. |
| `luncur_workqueue_depth{controller}` | operator, build | Items waiting in the bounded work queue. |
| `luncur_workqueue_process_duration_seconds{controller}` | operator, build | Time to process one work queue item. |
| `luncur_informer_synced{controller}` | operator, build | `1` after initial informer cache sync. |
| `luncur_informer_sync_duration_seconds{controller}` | operator, build | Initial cache sync duration. |
| `luncur_watch_errors_total{controller}` | operator, build | Informer watch errors. |
| `luncur_deployments_total{result}` | operator | Application rollout outcomes (`succeeded`, `failed`) once per generation. |
| `luncur_deployment_duration_seconds` | operator | Observed rollout time to a terminal state. A restart that first sees an already terminal status does not emit a fabricated sample. |
| `luncur_builds_total{result}` | build | Terminal Build outcomes (`succeeded`, `failed`). |
| `luncur_build_duration_seconds` | build | Time from Build creation to a persisted terminal outcome. |
| `luncur_leader_election_is_leader` | operator, build | `1` while this replica holds the controller Lease. |

Each replica exposes only its own metrics; Prometheus aggregates replicas.
Counters and histograms reset on process restart.

## Optional Prometheus Operator resources

The standard manifests do not include or require monitoring CRDs. If the
Prometheus Operator is installed, optional scrape Services, a ServiceMonitor
and a PrometheusRule with baseline alerts are provided:

```sh
# Manual Prometheus or pod-based scrape: Services only (no CRDs).
kubectl apply -f deploy/native/observability/prometheus/services.yaml
# Prometheus Operator CRDs installed:
kubectl apply -k deploy/native/observability/prometheus
```

Review the alert thresholds and namespace, retention and RBAC of your
monitoring stack before applying. Without the Prometheus Operator, scrape the
named `metrics` container port with your existing Prometheus pod/endpoint
discovery configuration. The example Services are optional and expose no
public ingress.

## Deliberate limits of this slice

Kubernetes audit logging and external log/retention backends remain the source
for audit and long-term logs (see the operator guide). Structured log
correlation IDs and optional OpenTelemetry trace export are not implemented
by this slice. The metrics alone do not establish throughput or capacity;
use a reproducible workload-level load test before sizing limits.

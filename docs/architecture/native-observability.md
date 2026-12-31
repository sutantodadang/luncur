# Native runtime observability (experimental)

The native operator, optional Build controller and optional dashboard expose
Prometheus text-format metrics without a database, agent sidecar or mandatory
Prometheus Operator. Metrics are opt-in on an explicit listen address so the
default local dashboard, legacy server and existing installations do not open
new ports.

```sh
luncur operator --namespace luncur-apps --metrics-address=:9090
luncur build-operator --namespace luncur-builds ... --metrics-address=:9090
luncur native-dashboard --namespace luncur-apps --metrics-address=127.0.0.1:9090
# Scrape http://<address>/metrics
```

`--metrics-address` defaults to empty (disabled). The sample Kubernetes
manifests enable `:9090` on the named `metrics` container port and add
`prometheus.io/*` scrape annotations. Metrics never share the dashboard's
public/loopback HTTP listener or its origin checks. The metrics listener is
read-only, unauthenticated and separate; bind it to a trusted interface or
restrict it with NetworkPolicy. It exposes counts and timings only: label
values are fixed enums (controller, source kind, HTTP method, route pattern,
status class, result), never application names, namespaces, users, URLs,
image references or request paths.

Team dashboard deployments have an ingress NetworkPolicy that only permits
the identity gateway to port 8080. To scrape the dashboard in-cluster, add an
ingress rule allowing your Prometheus namespace to TCP port 9090, and keep the
metrics listener off public ingress.

## Metrics

All three components expose Go runtime and process metrics:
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
| `luncur_http_requests_total{method,route,status}` | dashboard | HTTP requests by method, bounded route pattern and `2xx`/`3xx`/`4xx`/`5xx` class. |
| `luncur_http_request_duration_seconds{method,route}` | dashboard | HTTP request duration, excluding long-lived `/events` streams. |
| `luncur_sse_active_connections` | dashboard | Current SSE clients on this replica. |
| `luncur_sse_connections_total` | dashboard | Accepted SSE connections. |
| `luncur_sse_reconnects_total` | dashboard | SSE connections opened by a client reconnect attempt after the first connection. |
| `luncur_sse_rejected_total` | dashboard | Connections rejected at the per-replica client limit. |
| `luncur_sse_connection_duration_seconds` | dashboard | SSE connection lifetime. |
| `luncur_sse_events_sent_total` | dashboard | Delta events written to clients. |
| `luncur_sse_slow_consumers_total` | dashboard | Clients disconnected because their 64-slot buffer filled. |
| `luncur_sse_dropped_events_total` | dashboard | Events dropped on slow-consumer eviction. |
| `luncur_sse_send_errors_total` | dashboard | SSE write/flush failures. |
| `luncur_informer_synced{source}` | dashboard | `1` after a resource source cached its initial state. |
| `luncur_watch_connected{source}` | dashboard | `1` while a source watch is connected. |
| `luncur_watch_failed{source}` | dashboard | `1` after a source list/watch failure. |
| `luncur_watch_errors_total{source}` | dashboard | Source list/watch failures. |
| `luncur_watch_connections_total{source}` | dashboard | Established watches, including reconnects. |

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
by this slice. No benchmark or throughput number is claimed here; use the
endpoint with a reproducible load test before sizing limits.

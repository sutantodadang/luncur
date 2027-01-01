# Native live dashboard (experimental)

The native dashboard is a separate, optional **read-only by default** view of the Kubernetes-native runtime. It does not start the legacy Luncur HTTP server, open SQLite/PostgreSQL, or depend on Redis. Install the [native operator](native-operator.md) first. [Native Builds](native-build.md) are optional.

## Launch locally

Use the same kubeconfig and context you use for kubectl:

```sh
luncur native-dashboard -n luncur-apps --build-namespace=luncur-builds
# http://127.0.0.1:8080
```

Omit `--build-namespace` when the Build CRD is not installed. The dashboard uses the caller's Kubernetes credentials; give the caller list/watch permissions for Applications, Releases and Deployments in the application namespace, and Builds in the optional build namespace. By default it listens on `127.0.0.1:8080`; use `--port` to change the port.

## Optional in-cluster installation

First install `deploy/native` and, if wanted, `deploy/native-build`. Build or publish an image containing the new command and set the trusted image in your Kustomize overlay (the example uses `luncur-native:dev`).

```sh
# Applications, Deployments and Releases only:
kubectl apply -k deploy/native-dashboard
# Or include the optional Build namespace:
kubectl apply -k deploy/native-dashboard/with-builds

kubectl -n luncur-native-system rollout status deploy/luncur-native-dashboard
kubectl -n luncur-native-system port-forward deploy/luncur-native-dashboard 8080:8080
# Open http://127.0.0.1:8080
```

The sample Deployment has two independent replicas and namespace-scoped read-only Roles. It intentionally has **no Service or Ingress**, listens inside the pod on loopback only, denies ordinary ingress when the cluster enforces NetworkPolicy, and rejects non-loopback Host headers and cross-origin requests. Port-forward access depends on Kubernetes RBAC for the pod and port-forward subresource. A port-forward session is tied to one pod; reconnect the tunnel if that pod disappears. On a local kubeconfig launch, other local processes able to access loopback can read the dashboard. Treat it as an operator's private tool, not a multi-user authenticated service.

Do not expose it through an unauthenticated proxy, public tunnel, or ingress. Mobile access requires a secure local tunnel with a loopback endpoint; the responsive layout itself works independently of device width. For authenticated team access, use the separate [OIDC gateway and Kubernetes RBAC mode](native-dashboard-team.md). The original loopback deployment is not a public service.

## Live behavior and scale

One shared Kubernetes list/watch per resource kind/namespace per dashboard process is maintained using client-go informers. The Deployment watch filters Luncur-managed resources and checks their Application owner reference. Raw object specs, annotations, status messages, environment values, ConfigMap and Secret references are not retained in the informer projection or serialized to browsers. Kubernetes still returns full authorized objects to the watch client, and list/watch Deployment permission permits reading its spec via the Kubernetes API. Scope the service account to trusted namespaces; it has no Secret or ConfigMap read permission. The cache includes only selected metadata, status, image reference, revision and replica counts. A Release marked Recorded means the CRD exists, not that the registry image is currently reachable.

Each browser opens one server-sent event (SSE) connection. An atomic initial snapshot is followed by keyed upserts, deletions and watch health transitions; identical projected state produces no event. No polling loop or watch per browser, shared SQL state, leader election, event replay log, or external message broker is required. Reconnects always get a fresh snapshot from the selected replica. The dashboard marks disconnected/unavailable resource sources and retains last known rows visibly as cached data. Heartbeats and a browser-side connection watchdog detect stale streams. Browser filters, open CLI details and scroll position are not reset by ordinary resource changes; the browser only renders 50 matching rows per page, and long values wrap at mobile widths.

Each replica limits simultaneous SSE clients (default 128, configurable with `--max-clients`, up to 1024), uses 64 delta slots per client, and disconnects slow consumers instead of blocking Kubernetes watches. Per-write deadlines limit stuck connections. Watch/cache size scales with namespace resource count, not connected browsers; use namespace quotas and appropriate pod resource limits for large teams. Readiness requires all configured sources to be initially synchronized and connected; the UI can still show partially available sources in local mode. This implementation has no measured throughput or availability SLA yet.

The initial dashboard is read-only by design. It shows the equivalent Kubernetes inspection command on every resource row and updates automatically after changes made with kubectl or native release/build commands. The default read-only mode does not replace the legacy panel or provide raw env editing, build submission, promotion, log querying or destructive actions. The optional [team mode](native-dashboard-team.md) authorizes read access by default, with [explicit authenticated Application mutations](native-dashboard-mutations.md) available separately. Audit/log retention remains in external collectors.

## Metrics

Pass `--metrics-address=:9090` (or a loopback address) to expose Prometheus
metrics for HTTP requests, SSE connections, slow consumers, dropped events and
watch health on a separate listener. It is disabled by default and never uses
the dashboard's public/loopback origin. See [native observability](native-observability.md).

## Validate

```sh
go test -race ./internal/nativedashboard
# Real Chromium browser test (Python Playwright plus Chromium/Chrome installed):
LUNCUR_BROWSER_TEST=1 go test ./internal/nativedashboard -run '^TestNativeDashboardBrowser$' -v
```

PR CI includes a native operator Kind watch/SSE round trip and the browser coverage.

## Optional live scheduled and manual job views

Enable `--include-jobs` to add namespace-local CronJob and Job tabs to the
existing SSE stream. The opt-in adds two shared watches, not a watcher per
browser or Job. It shows native Application-owned schedules, scheduled Jobs
from native CronJobs, and explicit `native-job run` Jobs with Release metadata.
A CronJob Ready status describes a configured schedule, not successful past
execution. Job state and completion counts reflect Kubernetes status; logs
and historic results after TTL deletion remain external.

Add the permission to the dashboard's own identity before enabling the
flag. In team mode **each authorized viewer** also needs list/watch on both
batch resource types in that application namespace; the existing scope
authorization remains fail-closed. For example, create a separate
namespace Role:

```sh
kubectl -n luncur-apps create role luncur-native-dashboard-jobs \
  --verb=list,watch --resource=cronjobs.batch,jobs.batch
kubectl -n luncur-apps create rolebinding luncur-native-dashboard-jobs \
  --role=luncur-native-dashboard-jobs \
  --serviceaccount=luncur-native-system:luncur-native-dashboard
```

Bind the same role only to intended team viewer identities if using team
mode, and add the flag to your dashboard deployment or CLI. Existing
installations keep their previous permissions and UI when the flag is
omitted. Resource labels and owner-reference shapes filter displayed
objects; they are not independent attestation or per-object authorization.
The bounded projection excludes raw Pod templates, Secret values and
arbitrary annotations. The view cannot create, cancel, rerun or mutate Jobs.

## Authorized staging SSE load probe

The ordinary Kind HA test opens 128 real streams across two dashboard
replicas and verifies a live rollout update. To also measure an authorized
team dashboard through your staging HTTPS gateway, run the separate
opt-in probe. Prepare a dedicated `luncur-load-*` staging namespace,
a Ready sentinel Application, a correctly scoped team dashboard deployment
and read-only OIDC identities. If Builds are enabled, provide the explicit
`luncur-load-*` build namespace too. Obtain the sentinel's exact UID
independently; the probe must not accept a same-name replacement or a
snapshot from another tenant.

Use an existing gateway that accepts a bearer token for these requests
and passes the Kubernetes-accepted ID token to the dashboard. Do not
disable authentication or certificate verification to run a test. Supply
a private, regular token file with permissions 0600, containing either a
single authorized staging token or one distinct authorized token per
simulated user (whitespace-separated). Use short-lived tokens valid
throughout the ramp and hold period. The runner reads them locally,
never prints them, does not follow redirects, and only uses verified HTTPS
with the explicit origin. Ensure the staging operators approve the load.

```sh
LUNCUR_STAGING_LOAD_E2E=1 \
LUNCUR_LOAD_ORIGIN=https://staging-dashboard.example.com \
LUNCUR_LOAD_NAMESPACE=luncur-load-team \
LUNCUR_LOAD_APPLICATION=sentinel LUNCUR_LOAD_APP_UID="$REVIEWED_SENTINEL_UID" \
LUNCUR_LOAD_TOKEN_FILE=/private/staging-tokens.txt \
LUNCUR_LOAD_CLIENTS=128 LUNCUR_LOAD_RAMP_SECONDS=20 \
LUNCUR_LOAD_HOLD_SECONDS=90 LUNCUR_LOAD_P99_MS=3000 \
go test -tags e2e ./e2e -run '^TestNativeDashboardStagingLoad$' -count=1 -v -timeout 15m
```

The optional `LUNCUR_LOAD_BUILD_NAMESPACE` must match the configured
build scope. The test ramps up to 1–1024 concurrent clients during
1–60 seconds, requires every client to receive a healthy complete snapshot
with the reviewed sentinel and the expected namespace scope, and measures
p50/p95/p99/max time to that snapshot. It then holds all connections alive
for 60–600 seconds, longer than the 30-second dashboard authorization
lease, requires heartbeat frames, and fails on disconnects, authorization
loss, unavailable sources, wrong-scope data or sentinel loss. Set a
pre-reviewed p99 time budget based on your workload and network; the
default 3000 ms is a drill threshold, not a Luncur SLA. It performs no
Kubernetes writes and does not retry failed connections or hide errors.
The probe is bounded and deliberately does not claim unlimited-scale
capacity. Test higher concurrency gradually with approved distributed
runners; size runner memory/file descriptors and dashboard pod connection
limits before starting.

The same-token case exercises shared reviews, not independent user
authorization capacity. For realistic team load use distinct identities
and vary namespace/resource counts, replicas, authentication paths and
background rollout churn in a controlled staging environment while keeping
the sentinel stable. Collect dashboard/cluster CPU, memory, throttling,
review/fanout metrics and gateway errors alongside the reported latency.
Separately exercise replica/node failure, reconnect and routing/rollback:
the uninterrupted-stream drill intentionally fails on connection loss;
it is not an HA or application traffic throughput SLA. No staging endpoint
or credentials are required for normal CI.

# Native readiness acceptance record

Status for the 2027-01-02 enterprise-readiness pass.

## Implemented and locally verified

- Runtime safety: staged/deactivated sources survive sweeps; retirement requires eligible owned same-namespace Ready target plus verified Service alias, ready endpoints, route or schedule transition. Conditional deletes use UID/resourceVersion preconditions. Target lookup paginates all pages, rejects ambiguous sources, and mutation paths fail closed on API errors. Both Application and Release CRDs are embedded/validated and namespace controllers are supervised with bounded retry.
- Stateless dashboard: `serve --profile=native` starts before `store.Open` and serves scoped native routes with caller-bound authorization contracts, conditional application changes, bounded watch invalidation SSE subscriptions, and lifecycle health endpoints.
- Progressive rollout: native Application spec/status rollout fields drive resumable canary/blue-green progression; `TestNativeRolloutResume` interrupts status updates after candidate creation, weight changes and stable promotion and verifies no duplicate children, preserved stable traffic and safe completion.
- Browser journey: `TestNativeDashboardBrowser` executed locally with Chromium and Playwright on two contexts at 320/390/768/1280 px; it drives deploy image (with duplicate-submit guard), ENV save, scale failure recovery and retry, promote, abort, rollback, preserved draft and passive observer updates. `TestUIDashboardBrowser` also passed.
- Operations: HTTP/stream metrics and structured logging helpers are bounded; optional history/artifact providers enforce tenant-scoped signed cursors and trusted HTTPS configuration; panel base/HA/autoscale Kustomize overlays render; capacity accounting/guard tests pass.

## Executed on local disposable Kind

- `TestDeployRoundTrip` passed against a fresh kind cluster.
- `TestNativeOperatorRoundTrip` passed with local `luncur-native:ha-e2e` image: tenant policy, legacy migration, release admission and replica failover (leader `luncur-native-5d959654fd-bsgrm` → successor `...9z947`).

## External/lab evidence still required

Real multi-node node loss, API partition, CNI enforcement, browser sessions, CSI snapshot recovery and PostgreSQL PITR require approved disposable infrastructure and credentials. Those drills are opt-in and are not claimed as passed here. Keep existing installations on compatibility mode until the specific gates pass.

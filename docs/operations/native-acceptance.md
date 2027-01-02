# Native readiness acceptance record

Status for the 2027-01-02 enterprise-readiness pass.

## Implemented and locally verified

- Runtime safety: staged/deactivated sources survive sweeps; retirement requires eligible owned same-namespace Ready target plus verified Service alias, ready endpoints, route or schedule transition. Conditional deletes use UID/resourceVersion preconditions. Target lookup paginates all pages, rejects ambiguous sources, and mutation paths fail closed on API errors. Both Application and Release CRDs are embedded/validated and namespace controllers are supervised with bounded retry.
- Stateless dashboard: `serve --profile=native` starts before `store.Open` and serves scoped native routes with caller-bound authorization contracts, conditional application changes, bounded watch invalidation SSE subscriptions, and lifecycle health endpoints.
- Operations: HTTP/stream metrics and structured logging helpers are bounded; optional history/artifact providers enforce tenant-scoped signed cursors and trusted HTTPS configuration; panel base/HA/autoscale Kustomize overlays render.

## External/lab evidence still required

Real multi-node node loss, API partition, CNI enforcement, browser sessions, CSI snapshot recovery and PostgreSQL PITR require approved disposable infrastructure and credentials. Those drills are opt-in and are not claimed as passed here. Keep existing installations on compatibility mode until the specific gates pass.

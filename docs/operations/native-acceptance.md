# Native readiness acceptance record

Status for the 2027-01-02 enterprise-readiness pass.

## Implemented and locally verified

- Runtime safety: staged/deactivated sources survive sweeps; retirement requires eligible owned same-namespace Ready target plus verified Service alias, ready endpoints, current Gateway parent/conditions/backend, EndpointSlice ownership/targets and schedule transition. Captured pre-cutover source/child identities are rechecked and deletes use UID/resourceVersion preconditions; drift reports pending cleanup. GitOps-owned fields survive partial updates while explicit empty lists clear fields. Target lookup paginates all pages, rejects ambiguous sources, and mutation paths fail closed on API errors. Both Application and Release CRDs are embedded/validated and namespace controllers are supervised with bounded retry and post-sync readiness.
- Stateless dashboard: `serve --profile=native` starts before `store.Open` and serves scoped native routes with caller-bound SSAR authorization, conditional typed application changes, dedicated Build submission, UID-validated Release promotion/rollback, bounded watch invalidation SSE subscriptions, an authenticated HTML native dashboard without anonymous scope leakage, and `/livez`/`/readyz`/`/startupz` plus `/metrics`. `--metrics-address` adds an optional private metrics listener; the server streaming write timeout is unbounded while SSE handlers terminate on cancellation.
- Progressive rollout: native Application spec/status rollout fields drive resumable canary/blue-green progression; `TestNativeRolloutResume` interrupts status updates after candidate creation, weight changes and stable promotion and verifies no duplicate children, preserved stable traffic and safe completion. Candidates receive no public weight before ready; Aborted is terminal for the rollout identity, stable routing is restored before candidate deletion, and cleanup errors are returned. Rollout status message is part of the CRD schema.
- Browser journey: `TestNativeDashboardBrowser` executed locally with Chromium and Playwright on two contexts at 320/390/768/1280 px; it drives deploy image (with duplicate-submit guard), ENV save, scale failure recovery and retry, promote, abort, rollback, preserved draft and passive observer updates. `TestUIDashboardBrowser` also passed.
- Operations: HTTP/stream metrics are wired on the native serving path and duplicate family registration stays healthy; optional history/artifact providers enforce tenant-scoped signed cursors, trusted HTTPS configuration, bounded byte caps and sha256 verification before writing to clients; history routes return explicit disabled status when no provider is configured; panel base/HA/autoscale Kustomize overlays render; capacity accounting/guard tests pass.

## Review regression evidence

- `TestReviewRetireRecreatedSource`, `TestReviewRetireUnreadyRoute`, `TestReviewCandidateSafety` and `TestReviewPreserveGitOpsField` pass.
- Equivalent permanent tests are in the normal suite: `TestNativeRetirementRejectsRecreatedSource`, `TestNativeRetirementRejectsUnreadyRoute`, `TestNativeUpsertPreservesGitOpsFieldAndClearsExplicitEmpty`, `TestRolloutCandidateSafetyAndTerminalAbort`, `TestKubernetesAccessServiceUsesSubjectAccessReview`, `TestNativeProfile*`, `TestScopedHistory*` and `TestS3ArtifactRepositoryRejectsOversizeBeforeExcessWrite`.

## Executed on local disposable Kind

- `TestDeployRoundTrip` passed against a fresh kind cluster.
- `TestNativeOperatorRoundTrip` passed with local `luncur-native:ha-e2e` image: tenant policy, legacy migration, release admission and replica failover (leader `luncur-native-5d959654fd-bsgrm` → successor `...9z947`).
- Local Kind native-profile process with a scoped ServiceAccount token: anonymous `/ui/` returned 401 HTML without scope leakage; authorized `/ui/` returned 200 HTML listing the Application; `/v1/native/tenant-a/access` returned SSAR-derived get/list capabilities; an account without RBAC received 403 for access, events and UI; `/livez`, `/readyz`, `/startupz`, `/metrics` and the private `--metrics-address` listener returned 200; `/history` returned explicit 403 without history RBAC; stale scale returned 409 and valid scale 202; build with an image payload returned 422 without changing the image; an authorized SSE stream emitted `sync` then `invalidate` after a real persisted Application update. No SQLite file was created.

## External/lab evidence still required

Real multi-node node loss, API partition, CNI enforcement, browser sessions, CSI snapshot recovery and PostgreSQL PITR require approved disposable infrastructure and credentials. Those drills are opt-in and are not claimed as passed here. Keep existing installations on compatibility mode until the specific gates pass.

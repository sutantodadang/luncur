# Legacy to native migration (experimental)

This is an additive, opt-in workflow for one supported Deployment or CronJob at a time.
It is not an in-place database conversion, a general-purpose Kubernetes
migration tool, or a replacement for the existing installer. No commands here
change the legacy workload, SQLite database, namespace, data or routing.
Do not switch the default runtime or advertise seamless upgrade until the
remaining feature gaps and production acceptance checks are closed.

## Compatibility audit

The source of truth for this migration is the actual legacy Deployment and
its related Kubernetes resources, not the potentially outdated SQL model.
The legacy configuration (including saved-but-unreleased env changes and
deployment history) must also be inventoried with the legacy owner before
cutover. The plan is intentionally conservative.

| Legacy capability | Native support / migration handling |
| --- | --- |
| Web/worker Deployment and single TCP Service | Supported: digest pin, replicas, CPU/memory, standard probes, service port, bounded preStop sleep and standard soft topology spread. |
| Environment / image pull secrets | Same-name target references can be created with `copy-config` or independently provisioned; data and type are checked in memory. No values or hashes of values are printed or written. Inline env and optional/interleaved envFrom are blocked. |
| CPU HPA | Standard CPU utilization only. Stage without HPA; reviewed bounds restored only by explicit activation. |
| Public domain, ingress, HTTPS/TLS, Gateway and internal DNS | Native Gateway API route cutover exists for supported legacy Ingress shapes after the target is Ready. Legacy Ingress, DNS and TLS are never modified; review Gateway listeners, TLS, DNS dependencies and NetworkPolicy before switching public traffic. |
| Health path, preStop, topology spread | Native now supports the legacy standard shapes. Custom probes/lifecycle/placement are blocked. Restricted security differs from legacy baseline; test image and policy compatibility. |
| Persistent volume / addon data | Native existing-PVC mounts; explicit same-name restored filesystem claims with distinct PVs and verified capacity can be staged. Final restore confirmation is required on activation. Opt-in retained CSI snapshot and same-namespace new PVC restore commands are available; cross-namespace/cluster snapshot import, database-specific backups and data verification remain administrator responsibilities. |
| Cron, ad-hoc Job, model/GPU and training | Standard legacy CronJob schedules can be explicitly migrated; standard NVIDIA GPU requests and legacy placement are supported; ad-hoc Jobs can be explicitly created from a reviewed Release using the manual Job CLI. Automatic legacy Job conversion, model-specific command/env, and distributed training remain unsupported. |
| Arbitrary YAML overrides, service accounts, additional ports/container args, custom sidecars | Unsupported configurations fail closed. |
| Application PDB, priority classes, quotas, project environments and preview | Native namespace quotas/RBAC and controller PDBs exist; standard app PDB is automatically recreated for replica floors of at least two; custom or overlapping PDBs block migration. Priority and project/environment mapping remain manual. |
| Builds, pipelines, git push, webhooks and release history | Native Build/Release primitives exist; legacy trigger/config/history conversion is manual. Protected tenants can stage using an independently published matching Release. |
| Backup schedules, notifications, uptime, metrics, status pages, audit history, AI/MCP, templates and addons | Not yet feature-equivalent in native mode. Keep legacy available until alternatives or explicit migration paths exist. |

## Inventory the legacy metadata before cutover

The legacy database can contain applications that have not produced a
Deployment yet, saved environment settings that were never released,
preview environments, project quotas and history. Inventory these from
a **consistent standalone SQLite backup** before planning the live objects:

```sh
# Create the standalone backup using SQLite's online backup API or an
# equivalent application-consistent offline procedure. Never read the live DB.
luncur migrate native inventory --database-snapshot=legacy-backup.db \
  --include-deployments --max-records=10000 > legacy-inventory.json
```

This read-only command opens the backup with immutable/read-only semantics,
rejects WAL/journal sidecars and refuses incomplete or oversized output.
Reports contain project/environment identities and namespace mappings,
quota and dependency counts, applications (including undeployed ones),
saved capacity/scaling and suspension metadata (not arbitrary configuration),
review flags and optional bounded deployment history with digest hashes.
It does not export environment keys or values, credentials, Git URLs,
raw image references, log paths, actor identities, arbitrary override
content or audit payloads. Keep the original backup encrypted for
historical retention and recovery.

The report is not an import or permission grant. Review per-environment
target namespaces, identity groups, quotas, saved configuration, build
and release history, and dependent services with their owners. Separate
environments change isolation and project-wide quota semantics; allocate
the intended capacity explicitly. Use the live cluster plan for each app.
A report with no review flags is not proof of migration readiness.

## Run a reviewed one-shot workload

Ad-hoc Jobs do not need a Luncur scheduler or another control plane database.
Publish a digest-pinned Release, review the namespace and configuration
references, and use the explicit Job runner:

```sh
# First, use server-side dry-run (default).
luncur native-job run version-a --context=staging --namespace=team-a \
  --release-uid=REVIEWED_RELEASE_UID --name=import-20270101-001 \
  --configmap=import-config --secret=import-credentials --deadline=1800
# Add --apply only after reviewing the exact run.
```

The command creates a single exclusive Job name, with zero retry budget,
a bounded active deadline and finished Job TTL. Kubernetes handles status,
logs, scheduling and cleanup. Check `kubectl get job`, `kubectl describe job`
and `kubectl logs job/NAME` in the same context/namespace. Export logs and
audit events independently before TTL cleanup; do not reuse run names.
A deadline or zero retry budget is **not** an exactly-once execution
guarantee; workloads must be idempotent.

The caller must already be a trusted Job launcher, with Release read and Job
create permissions. Ordinary Application writers, Release publishers and
the native operator are **not** granted Job creation by this CLI. In protected
namespaces keep direct Job creation restricted to trusted operators and use
namespace admission policy for any independent Job automation; direct Job
creation is not governed by the Application/Release approval webhook.
The runner never retrieves Secret values or uses a service account token.
Use a non-root compatible workload image. One-shot jobs may use NVIDIA
GPU capacity but not PVC mounts or arbitrary command/argument overrides.
This does not replay legacy Job runs or import old triggers.

## Prepare native on the existing cluster

A permanent upgrade does **not** require another VPS or another Kubernetes
cluster. Native workloads are staged in a separate restricted namespace on
the same cluster; the legacy runtime stays available until every dependency
has a verified migration and rollback path. On an existing legacy VPS, do not
use the disposable trial installer, uninstall K3s, overwrite the old binary,
or run the legacy upgrade command with an experimental build.

1. Take verified application-consistent backups of the legacy SQLite database,
   configuration/sealer key, PVCs, addons and external databases; preserve
   image digests, DNS/TLS and routing configuration. Record the actual cluster
   context and available capacity. Rehearse on a restored staging cluster first.
2. Obtain the reviewed native image and matching CLI from the Native trial
   artifact (or build both from the same reviewed commit). Verify the archive
   checksum, bundled checksums and binary version before use. On single-node
   K3s import the exact image with `sudo k3s ctr images import image.tar`.
   On multi-node clusters publish a trusted digest-pinned image to a registry
   accessible to all nodes instead.
3. For the **first** native tenant on a single-node legacy VPS, use the
   bundle's separate guarded preparation script, not `install.sh`. Use the
   actual legacy application namespace and a new native tenant name. After
   verifying and importing the bundle, first produce a read-only plan:

   ```sh
   sudo bash prepare-migration.sh plan \
     --kubeconfig /etc/rancher/k3s/k3s.yaml --context default \
     --source-namespace luncur-acme --target-namespace acme-native > prepare-plan.txt
   ```

   Review all proposed CRDs, namespaces, quotas, policies, RBAC and
   operator image; obtain the 64-character `planID=` value from the file.
   The same arguments must be used for apply, with the reviewed plan ID:

   ```sh
   sudo bash prepare-migration.sh apply \
     --kubeconfig /etc/rancher/k3s/k3s.yaml --context default \
     --source-namespace luncur-acme --target-namespace acme-native \
     --plan-id REVIEWED_PLAN_ID
   ```

   Review the actual context and prepare
   staging before production. For a public Gateway-enabled tenant, include
   the same explicit `--gateway` and data-plane namespace/label/backend port
   flags on **both** calls, as described in [tenant provisioning](native-tenancy.md).
   The operator image is local-only, so it must have been imported into the
   single eligible node. The fingerprint binds cluster/source identity,
   node, commit, source workload names and proposed manifests; it does not
   replace the per-application migration plan. The script refuses existing
   native CRDs or destination namespaces, applies only create operations,
   preflights admission in phases, waits for the operator rollout, and
   never stops, restarts or modifies a legacy workload. It does not roll
   back a partial preparation automatically; inspect new native resources
   after any failure. Do not delete shared CRDs to retry.

   For multi-node clusters or a cluster with existing native CRDs, review
   the current schemas and trusted operator namespace independently, use
   a digest-pinned registry image and [tenant provisioning](native-tenancy.md)
   to render an additional tenant. Never overwrite shared CRDs or deploy
   two independently elected operators against one namespace.
   A version candidate tag also runs the Native trial workflow for the same
   commit, so the bundle's standalone CLI and local operator image match the
   candidate server installed through Settings → Update. Confirm `COMMIT`
   against the reviewed tag commit before using it; the matching bundle still
   does not authorize cutover or change the default runtime.
4. Run the bundled binary directly (`./luncur migrate native ...`), using
   explicit source/target namespace and context, first for an audited low-risk
   application. The existing panel and its data are not overwritten. Run
   `./luncur native-dashboard -n acme-native --context=prod --port=18080`
   using appropriately restricted credentials for a loopback-only observer;
   use an SSH tunnel, never an unauthenticated public listener.

Only proceed to the following cutover steps after documentation, the live plan,
dependency connectivity, data restoration and actual target capacity have been
reviewed. This is an incremental migration, not an automatic production upgrade.

## Prerequisites and boundaries

* Use the **same cluster** with explicitly selected Kubernetes context. This
  command is not a multi-cluster migration. Select one source Deployment
  labelled as legacy Luncur managed and a separate, existing destination
  namespace with restricted Pod Security and its native controller installed.
* The caller needs read access to the two namespaces, source Deployment,
  Services, HPAs, PodDisruptionBudgets, Pods, referenced Secrets/ConfigMaps in both namespaces and
  destination native resources, including Release read access when using
  `--release`. Mutations require create/patch/delete access to
  the destination Application only. Keep these migration privileges separate
  from ordinary team access. No cluster-admin credential is manufactured.
* Review and provision target configuration and registry credentials through
  your authorized secret-management system. No Secret or ConfigMap is copied
  automatically. Both sets must match, and identity/version changes invalidate
  approval. Do not put Secret values in a plan file or console logs.
* Verify the source image digest in the registry and among the running Pods.
  If the source Deployment uses a tag, supply a verified digest for the same
  image repository with `--image`. The tool checks shape and repository, not
  actual digest provenance or image security.
* Freeze conflicting changes during each step. A Kubernetes GET/POST across
  distinct objects is not a transaction. Keep legacy intact and take independent
  verified backups. In particular, preserve staged-but-unreleased settings and
  database/volume data outside this tool.
* A protected-release admission policy may reject direct images. Use the
  established separate publisher/approver workflow for that tenant; this
  migration must not bypass admission policies. Have the authorized publisher
  create an immutable target Release with the exact verified source digest.
  Use the exclusive approver's credentials, with explicit read-only source
  and destination inventory permissions, for plan/apply/activate. Supply
  `--release=<name>` on **both** plan and apply. If the source still uses a
  mutable tag, supply an independently verified `--image` as well. The
  reviewed Application selects the Release by name and UID instead of a
  direct image. A deleted/recreated, terminating or digest-mismatched Release
  blocks apply/activation. Migration never publishes, modifies or deletes
  Releases, and Kubernetes still authorizes every mutation.

## Plan and stage

Use the updated native CRD and controller before staging. Review the returned
JSON with your administrator, including blockers and warnings. Preserve the
plan file privately for activation; it includes infrastructure identities and
reference names, not values. A nonzero exit code for blockers is intentional.

```sh
luncur migrate native plan web --source-namespace=luncur-acme \
  -n acme-native --context=prod > migration-plan.json

# Review migration-plan.json and obtain its exact planID.
PLAN_ID=$(jq -r .planID migration-plan.json)

luncur migrate native apply web --source-namespace=luncur-acme \
  -n acme-native --context=prod --plan-id="$PLAN_ID" --dry-run

luncur migrate native apply web --source-namespace=luncur-acme \
  -n acme-native --context=prod --plan-id="$PLAN_ID"

luncur migrate native status web -n acme-native --context=prod
```

To review every legacy-managed Deployment and CronJob in a source namespace
without writing anything, run a read-only batch plan:

```sh
luncur migrate native plan --all --source-namespace=luncur-acme \
  -n acme-native --context=prod > migration-plans.json

luncur migrate native status --all -n acme-native --context=prod
```

The batch output contains one independently fingerprinted plan per application,
sorted by name and bounded to 100 workloads. `--all` rejects per-application
overrides (`--image`, `--release`, `--workload-kind`); plan those applications
individually. A name shared by a legacy Deployment and CronJob is blocked
instead of selecting one. Review every blocker and warning before applying.
`status --all` lists only migration-owned Applications in the target namespace
and still shows each application's staged state separately.

After reviewing the batch file, preflight all plans and stage every Application
in one command:

```sh
luncur migrate native apply --all --plan-file=migration-plans.json \
  -n acme-native --context=prod --dry-run

luncur migrate native apply --all --plan-file=migration-plans.json \
  -n acme-native --context=prod
```

Batch apply runs server-side dry-run admission for every plan before creating
any object. A failed preflight writes nothing. During the create loop a later
failure stops remaining writes and reports already-staged items, which can be
removed with batch rollback using the same plan file:

```sh
luncur migrate native rollback --all --plan-file=migration-plans.json \
  -n acme-native --context=prod --dry-run

luncur migrate native rollback --all --plan-file=migration-plans.json \
  -n acme-native --context=prod
```

Batch rollback checks every live Application against the reviewed plan ID and
untouched staged state before deleting anything; it never removes activated
Applications, legacy resources or copied configuration.

## Copy referenced configuration

`copy-config` copies only the ConfigMaps and Secrets directly referenced by the
supported legacy workload's envFrom and imagePullSecrets into the restricted
target namespace. It is create-only and idempotent: identical target objects are
reported unchanged, differing targets are refused, and configuration values are
never printed. Delete manually provisioned/created target objects yourself;
migration rollback does not remove them.

```sh
luncur migrate native copy-config web --source-namespace=luncur-acme \
  -n acme-native --context=prod --dry-run

luncur migrate native copy-config web --source-namespace=luncur-acme \
  -n acme-native --context=prod
```

Use the same `--image` argument for plan and apply when pinning an image.
`plan` is read-only; apply re-reads live state and refuses a changed or blocked
fingerprint. Apply always performs actual server-side dry-run admission before
creating the Application, and uses create-only semantics. The result is a
private Service for web workloads and a zero-replica Deployment, or a suspended
CronJob for scheduled workloads. No route,
HPA, application Pod, PVC, Secret, or ConfigMap is created by the migration
command. Native controller owns generated children; it never adopts unrelated
objects. A custom admission webhook is trusted Kubernetes infrastructure; if it
changes the proposed spec, the migration refuses to continue. Inspect any
unexpected mutation immediately.

## Scheduled workload migration

For a legacy standard numeric five-field CronJob, use the same commands with
`--workload-kind=cron` on **plan and apply**. The target Application is
staged with `cron.suspended: true`, not a Deployment. No Job runs during
staging. Schedule, image, supported resources, environment references and
time zone are preserved; the native CronJob uses Forbid concurrency, a bounded
missed-run deadline (60 seconds if the legacy value was absent), bounded
history and two retries. Custom JobTemplate settings and volumes are blocked. Standard NVIDIA GPU shape is supported when the runtime and quota are independently provisioned. Prior Job history is never copied.

Before activation, suspend the source through its legacy owner and wait for
all legacy scheduled/manual Jobs and non-terminal Pods to finish. Activation
checks the source CronJob identity/suspend state and active Jobs/Pods, then
unsuspends only the untouched target with the reviewed schedule. Kubernetes
owns actual scheduling. A schedule marked Ready means configured, **not**
that any particular execution succeeded. Freeze source triggers and check
missed-run policy and duplicate-sensitive operations before cutover.
Initially suspended source schedules remain suspended; enable manually after
review. CronJob activation/abandonment is separate from migration of actual
external data or job outputs.

## Existing PVC migration

The [native CSI recovery procedure](native-operator.md#recover-csi-filesystem-volumes)
can request a retained snapshot and restore a **new** PVC in the same
namespace. For this cross-namespace legacy migration, the storage
administrator must independently provision a snapshot in the target namespace
or restore using the provider/application backup tools. The migration planner
continues to require distinct bound PVs and explicit restore confirmation.

Volume data is never copied, resized, deleted or adopted by Luncur. Back up
source data independently (CSI snapshots or database/application-specific
backup), restore it into a **different** bound filesystem PVC with the same
name in the target namespace, and verify the restore. Luncur checks claim/PV
identity, capacity, access mode and explicit supported volume mounts. Native
writable mounts allow only one replica without an HPA and use Recreate to
avoid overlapping writers; read-only multi-replica mounts need compatible
RWX/ROX storage. ConfigMap/Secret/hostPath/raw block or custom subPath volumes
are not migrated by this command.

Include `--restored-volumes` on **both** plan and apply for this procedure.
After source quiescence, verify final application-consistent data sync on the
same target claim and add `--confirm-volume-restore` to activate (including
dry-run). Never use the flag as a substitute for checking the data. If the
claim identity or spec/resourceVersion changes, discard the staging plan and
review a fresh one. Kubernetes metadata cannot prove content integrity;
production backups, restore drills, encryption and storage failover must be
validated separately. Rollback/GC never owns the independently provisioned
PVCs.

## Activate and cut over

Activation is deliberately **not** zero-downtime automated routing migration.
It prevents duplicate legacy and native workers by requiring the legacy owner
to disable any HPA, scale to zero, and wait for all old Pods to disappear.
Freeze deploy/webhook/scale operations for the source. Recheck backups and
prepare a traffic switch/rollback window separately. Do not delete the source.

```sh
# First, through legacy Luncur, disable autoscaling and stop the source.
# Verify the intended source is stopped and the original data is intact.
# Use the exact target UID returned by status.
luncur migrate native activate web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID" --dry-run

luncur migrate native activate web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID"
```

The activation checks the original plan fingerprint, unchanged configuration,
source/target identities and matching workload settings. Deployments require
zero source replicas, absent source HPA and no source Pods; scheduled
workloads require a suspended source and no active Jobs/Pods. It restores the
reviewed replica count and HPA through a UID/resourceVersion-guarded patch,
without public routing. Verify actual Ready/available replicas, image health,
service dependencies, access policy, and source-to-target data integrity
before separately switching Gateway/DNS/TLS. Cross-object checks are not
transactional; external controllers or operators must not restart the source.
For retained legacy database/addon connections, a default-deny tenant may
need explicit egress before activation. Use the
[reviewed legacy dependency policy](native-tenancy.md#retain-a-legacy-database-or-addon-during-migration)
for standard legacy headless addon Services. Review DNS and existing
connection URLs, dependency ingress, credentials and actual application
connectivity without exposing the addon or loosening tenant-wide policy.
This does not move the addon or its data; leave its lifecycle controlled
by the existing owner until database migration is validated.

Applications whose reviewed desired count was zero can remain staged; manually
review and change desired state if activation is later needed.

### Verify the native routing and backend

After configuring the reviewed Gateway route (and deliberately resolving
legacy route conflicts), validate the live route before declaring cutover
healthy:

```sh
luncur native-route verify web --context=staging -n acme-native \
  --uid="$TARGET_UID" --https-path=/health
```

This is a read-only acceptance check, not a route switch. It checks the
Application UID/current Ready generation, its owned ready Deployment and
declared image, matching Service and simple HTTPRoute, the Gateway's current
Accepted/Programmed status, Accepted/ResolvedRefs reported by the matching
GatewayClass controller, and enough distinct ready nonterminating Pod
endpoints in owned EndpointSlices. It fails closed on route drift, stale
conditions, unexpected ownership, missing endpoints, or incomplete lists.
The caller needs read access to these resources, including the shared
Gateway/GatewayClass, but no new operator permission is granted.

Optional `--https-path` performs an HTTPS GET to each declared hostname
from the caller's network with normal certificate validation, bounded
timeouts and no redirect following; only 2xx counts as success. It neither
reads response bodies nor sends credentials. A successful result is a
point-in-time control-plane and reachability check, not proof of route
uniqueness, destination identity, all regional paths, or transaction/data
integrity. Verify that old Ingress/HTTPRoute resources, DNS, TLS listener
authorization, and real business flows target the intended destination;
run rollback and load drills before release.

## Abandon staging or roll back production

Before activation, undo an untouched staging Application using its explicit
UID:

```sh
luncur migrate native rollback web -n acme-native --context=prod \
  --uid="$TARGET_UID"
```

Rollback is create-only migration abandonment, not an automatic recovery from
an active production cutover. It rejects edited, activated, renamed/recreated
or mismatched objects. UID and resourceVersion preconditions guard against
concurrent edits; foreground garbage collection may remove only owned native
children. Target configuration and legacy objects remain. Do not use this
command as data rollback.

After activation, remove/switch traffic deliberately, freeze native and legacy
deployments/triggers, and withdraw any migration-managed route using the route
rollback below. The new guarded rollback commands restore only the reviewed
inactive Application spec (zero replicas/no HPA, or suspended CronJob) and
then inspect actual native resources. They require the reviewed original plan
and UID, never write the legacy source, and retain the Application, Release,
PVCs and configuration.

```sh
# Preview first (server-side admission; defaults to dry-run).
luncur migrate native deactivate web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID"

luncur migrate native deactivate web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID" --apply

# Retry only the read-only check until it succeeds.
luncur migrate native verify-drained web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID"
```

Deactivation rejects changed active settings, route/spec drift and mismatched
plan or identities; edited targets require manual recovery. Changing desired
state does **not** prove drain. Verify-drained checks the
native controller's current suspended generation, checks no matching
autoscaler/HTTPRoute, verifies the owned zero-replica Deployment and its
ReplicaSets/Pods or suspended CronJob and terminal Jobs/Pods, and rereads the
Application revision. It fails closed on incomplete lists or read errors.
It is a point-in-time observation, not a transaction or a proof that unrelated
controllers, external traffic or independently submitted Jobs are stopped.
The caller needs read permissions on these resources, and patch permission for
the explicitly reviewed Application; no additional operator privilege is
granted. An activated-then-deactivated Application cannot be mistaken for
untouched staging or silently reactivated.

Only after verifying source identity, independent traffic/trigger shutdown,
and reconciling any writes and external state, restore legacy traffic/workload
through its owner. Test recovery before enabling production writes. Never
restart both stateful consumers at once.

## Public Gateway route cutover

After the activated target Application reports Ready, attach an explicitly
reviewed native Gateway route derived from the supported legacy Ingress shape:

```sh
luncur migrate native route web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID" \
  --gateway=public --gateway-namespace=gateway-system --dry-run

luncur migrate native route web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID" \
  --gateway=public --gateway-namespace=gateway-system
```

Route cutover verifies reviewed plan identity, live namespaces, target Ready
status, an unchanged target spec, the supported legacy Ingress shape (one rule
per host, `/` Prefix to the legacy app Service on port 80, at most 16 hosts),
and an existing live target Gateway. It patches `spec.route` with UID and
resourceVersion preconditions after server-side dry-run admission and records
the route digest. It does not modify legacy Ingress, DNS, TLS or Gateway
listeners. Verify route acceptance and switch public traffic deliberately.
Remove only a migration-recorded route (refuses edited routes and other drift):

```sh
luncur migrate native route web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID" --remove --dry-run

luncur migrate native route web -n acme-native --context=prod \
  --plan-file=migration-plan.json --uid="$TARGET_UID" --remove
```

## Release gates

- [ ] Feature gaps in this audit resolved or explicitly supported by compatible
  alternatives with an upgrade path.
- [ ] Representative legacy workloads migrated in an isolated staging cluster,
  including configuration drift, restricted image compatibility, routing, TLS,
  data restore and rollback.
- [ ] Native HA and node/zone failure, resource quotas/network isolation,
  external retention and realistic multi-user/churn load tested on the target
  topology. Record isolated staging results for
  [CSI snapshot restore](native-operator.md#real-csi-recovery-drill),
  [PostgreSQL and object-store PITR](native-postgres.md#real-base-backup-and-point-in-time-recovery-drill),
  [external Release artifact verification](native-operator.md#verify-restored-external-release-artifacts)
  and [authorized SSE load](native-dashboard.md#authorized-staging-sse-load-probe).
  Preserve commit/image digests, topology, actual timings, error budgets,
  test scope and raw evidence privately. A compiled/skipped opt-in test or
  successful schema check is **not** a passing infrastructure drill.
- [ ] Legacy installer/database remains supported through the transition;
  native mode is not made default by this change.

### Legacy dashboard upgrade readiness

A compatibility server version can be installed through the existing **Settings
→ Update** form by entering its published image tag. This only rolls the legacy
Deployment; it does not change the runtime, create native CRDs, or migrate
workloads. A release candidate (for example, `vX.Y.Z-rc.1`, with actual numeric
version components) is an explicit opt-in: the release workflow publishes the
versioned images and marks the GitHub release as a prerelease without updating
any of the three stable `:latest` image aliases. The normal CLI latest-release
lookup continues to select a stable release. A prerelease is not a production
acceptance result.

After installing a compatible version, open **Settings → Native migration →
Review migration readiness** as an install administrator. The report reads a
consistent metadata transaction from the running legacy database (including
committed WAL changes) and can be downloaded as redacted JSON. It contains
project/environment mappings, application review flags, dependency counts and
history counts but no raw environment values, tokens, credentials or log paths.
The live page is capped at 1,000 records per section; use the offline inventory
command with a consistent backup and a reviewed limit for larger installations.

The report is not a backup, an admission check, or a live workload plan. It
does not itself authorize staging, changes traffic, retires a legacy workload,
or flips the default runtime. Continue with the separately reviewed bootstrap,
per-app migration, data restoration, route acceptance and rollback procedures
above. The same migration page can also run the guarded per-application
actions (plan, stage preflight/apply, activate/deactivate preflight/apply,
Gateway route attach/remove, verify drained and staging rollback) once the
target tenant and native CRDs are prepared out of band. Each inventory
application has a one-click plan button with an editable target namespace
field, optional create-only configuration copy, and automatic verification of
a tag-pinned source image from a running Pod's digest. The page can also create
an HTTP Gateway in the target namespace. Migrated applications show their
native phase/replica status in the legacy app list, sidebar tree and app
overview instead of the intentionally scaled-down legacy Deployment. Reviewed plan files are stored under the
server data directory and the buttons call the same `nativemigration`
service and admission guards as the CLI; preparing tenants, restoring data,
changing DNS/TLS and switching traffic remain explicit operator steps.
Do not expose the native dashboard publicly before OIDC/TLS and RBAC are
configured and verified.

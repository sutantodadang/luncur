# Native operator (experimental)

The native operator is an **opt-in greenfield runtime**, not a migration or replacement for `luncur up` / `luncur serve`. It requires an existing Kubernetes cluster (including K3s) and has no Luncur SQLite, PostgreSQL, Redis, local data directory, registry or message broker requirement. The Kubernetes API persists application desired state, the most recent status and a bounded set of immutable release references. Deployment, Service and HPA are native resources; Gateway API integration is optional. The default mode remains unchanged.

## Try on a disposable cluster

For a single-node VPS with a fresh K3s cluster, the [native trial package](https://github.com/sutantodadang/luncur/tree/main/deploy/native-trial) includes a commit-stamped local image archive, create-only installer and isolated namespaces. The Native trial workflow smoke-tests the package on kind before publishing its temporary artifact. This is an experimental trial, not a release or an upgrade of an existing cluster.

Build an image containing this commit (the sample tag is for a local kind cluster):

```sh
docker build -t luncur-native:dev .
kind load docker-image luncur-native:dev
kubectl apply -k deploy/native
kubectl -n luncur-native-system rollout status deploy/luncur-native
kubectl apply -f deploy/native/examples/application.yaml
kubectl -n luncur-apps get lapp -w
```

For external clusters, push that build to a reachable OCI registry and set the operator Deployment's image in a Kustomize overlay before applying. The manifests deliberately don't assume an existing Luncur release contains the experimental command.

The `Application` in the example runs an unprivileged web image with two replicas behind a private Service. In another terminal:

```sh
kubectl -n luncur-apps port-forward svc/native-hello 8080:8080
kubectl -n luncur-apps get deploy,svc,hpa
kubectl -n luncur-apps logs deploy/native-hello --follow
kubectl -n luncur-apps patch lapp hello --type=merge -p '{"spec":{"replicas":3}}'
kubectl -n luncur-apps delete svc native-hello
# The operator recreates the owned Service from the Application on watch events.
```

Change `spec.image` to a new **digest** (recommended) or tag to deploy a new image; change it back to roll back the desired image. This is ordinary Kubernetes rolling deployment rather than the legacy Luncur rollout engine. Do not use `kubectl rollout undo` for these Deployments: the controller will reconcile them to the declared spec again. `spec.kind: worker` omits the port and Service. Optional `servicePort` separates the ClusterIP/Gateway backend port from the container port, `healthPath` uses standard HTTP startup/readiness/liveness probes, `preStopSleepSeconds` (0–25) supports bounded termination draining, and `spread: true` adds soft hostname/zone distribution. Optional `scaling: {minReplicas: 2, maxReplicas: 10, targetCPU: 70}` enables a CPU HPA if metrics-server is present; the HPA owns the replica count instead of the operator. When changing scaling modes, confirm HPA convergence and capacity; the operator does not promise zero disruption for scaling transitions. `configMapRefs`, `secretRefs` and `imagePullSecrets` refer only to resources in the same namespace. Reference a new ConfigMap/Secret name or image revision to trigger a rollout if environment values change; updating an existing referenced object does not restart Pods automatically. Application images must support the restricted pod security profile (non-root, no extra Linux capabilities). Deleting an Application lets Kubernetes garbage collect its owned children, without touching unrelated resources or external data.

For Gateway API support, use `kubectl apply -k deploy/native-gateway` **instead** (requires a working Gateway API implementation, an existing Gateway with an appropriate listener and AllowedRoutes, DNS/TLS managed externally). Add an application route, e.g.:

```yaml
route:
  gatewayName: public
  gatewayNamespace: gateway-system
  hostnames: [hello.example.com]
```

The route config belongs under `spec`. The controller reports progress until the route reports Accepted and ResolvedRefs for the current generation. This is not external HTTP reachability or a certificate probe. Remove all application routes before disabling Gateway mode. Restrict allowed hostnames and namespace attachment on your gateway/admission configuration; only trusted users should create routes.

## Scheduled workloads (CronJob)

Use `kind: cron` to reconcile a Kubernetes CronJob instead of a Deployment.
Existing web/worker Applications cannot be converted to/from cron in place.
Apply the updated CRD and operator RBAC (batch/cronjobs) before upgrading the
operator. No additional scheduling service or database is required.

```yaml
spec:
  image: registry.example.com/report@sha256:<verified-digest>
  kind: cron
  cron:
    schedule: "0 8 * * *"
    timeZone: Etc/UTC
    suspended: true
    startingDeadlineSeconds: 60
```

Use standard numeric five-field cron syntax. A name may be at most 45 characters
to fit native CronJob names. Kubernetes schedules the Jobs with Forbid
concurrency, two retries, a bounded missed-run deadline (60 seconds by default)
and three successful/failed history entries. Choose the deadline explicitly
(10–86400 seconds) and understand Kubernetes suspend/resume behavior. Suspending
does not cancel active Jobs; wait for them before migration or changing traffic.
Cron workloads do not use replica scaling, HPA, Service, Gateway routes, spread
or PVC mounts. Native status reports schedule configured/suspended, not a
successful run; inspect native CronJob/Job status with kubectl. The [migration
workflow](native-migration.md) can stage standard legacy schedules safely.

## Existing persistent volumes (opt-in)

A native web or worker Application can mount independently provisioned
same-namespace filesystem PVCs. No PVC is created, resized, adopted or
deleted by the operator; administrators own backup/restore and storage lifecycle.

```yaml
spec:
  image: registry.example.com/app@sha256:<verified-digest>
  kind: worker
  replicas: 1
  volumeMounts:
    - name: data
      claimName: restored-data
      mountPath: /data
```

Mount names, claims and canonical paths must be unique; root, overlapping
and reserved paths are rejected. At most 16 PVCs are supported. Any writable
mount limits the Application to one replica without HPA; all volume-bearing
Deployments use Recreate so old and new Pods do not overlap during replacement.
For read-only multi-replica mounts provision appropriate shared storage;
Kubernetes/CSI enforce attachment and access mode. This does not provide
state replication or guarantee zero downtime/storage HA. Deleting an
Application does not delete the referenced PVC.

## Immutable releases and promotion

Update existing experimental installations by applying the updated native Kustomize manifests **before** starting a new operator image. Both the Application and Release CRDs and the updated read-only Release RBAC are required. Existing direct-image Applications still work without changes.

A Release is a namespace-local, immutable **image version**, not a deployed workload or a complete environment snapshot. Each Release must contain an OCI image pinned by its lowercase SHA-256 digest. Builds, images, SBOMs, provenance and other large files live in your registry or object storage, not in etcd. Publish your actual image digest from CI or a registry; the following is an illustrative manifest (replace the example digest and registry with real values):

```yaml
apiVersion: luncur.dev/v1alpha1
kind: Release
metadata:
  name: hello-v1
  namespace: luncur-apps
spec:
  image: registry.example.com/team/hello@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  sourceRevision: deadbeef
```

Create it with `kubectl create -f release.yaml` or have your CI/GitOps tooling create a uniquely named Release per image. `spec` cannot be updated; publish a new Release for the next version. Optionally include up to 16 `artifacts` that specify a `kind` (sbom, provenance, signature, attestation, logs or artifact), a credential-free `uri` (HTTPS, S3 or OCI) and the 64-character lowercase hex `sha256` checksum. The operator validates references but does **not** download, verify signatures, or claim that artifacts exist. Manage verification/admission, retention and registry credentials independently. Never embed secrets or signed URLs in Release objects.

To switch an existing Application atomically, using the same Kubernetes identity and context as kubectl:

```sh
luncur native-release promote hello hello-v1 -n luncur-apps
kubectl -n luncur-apps get lapp hello -w
kubectl -n luncur-apps get lrel
# Roll back the image by selecting an older retained Release:
luncur native-release promote hello hello-v0 -n luncur-apps
```

The command removes `spec.image` and sets `spec.releaseRef: {name, uid}` in one resourceVersion-guarded patch. Exactly one image source is allowed. Alternatively set the reference declaratively in GitOps and remove the direct image field; fetch the Release UID from your target cluster first. Do not use imperative promotion on an Application whose desired state is managed by GitOps unless that source is also updated. A Release is an explicit reference, not an automatically deployed build. Different Applications in the same namespace may select the same Release. Kubernetes RBAC governs who may create Releases and who may promote Applications. The operator can only read Releases and update the Application's status, not publish or delete Releases.

The UID pin prevents silently switching to another image if an old Release is deleted and recreated with the same name. If reconciliation cannot resolve the reference because it is missing, terminating or mismatched, it reports Failed without changing existing child resources. A valid replacement requires an explicit promotion. Status `resolvedImage` and `releaseRef` describe the **current resolved desired image**, not proof that all Pods are running it; use phase and observedGeneration for rollout progress. Changing only the reference to another Release with an identical digest does not restart Pods unnecessarily. Rollback selects the older image, not earlier Secret contents, route settings, data or volumes. A missing registry blob cannot be restored from a Release record alone.

### Archive old releases outside etcd

The sample install sets a ResourceQuota of 200 Release objects in `luncur-apps`; tune the quota and retention per namespace. No Release is created automatically per reconcile, no append-only history is written to application status, and no database or object store is required at runtime. Keep referenced and rollback-candidate Releases; export older records before deleting unreferenced CRDs. The export command streams a bounded, versioned JSON record to stdout, excluding arbitrary annotations, managedFields and labels. It does not fetch Secrets, log data or artifact blobs.

For example, using an existing authenticated S3 client and a unique cluster ID:

```sh
set -e
record=$(mktemp)
trap 'rm -f "$record"' EXIT
luncur native-release export hello-v0 -n luncur-apps --cluster-id prod-east > "$record"
uid=$(jq -r .uid "$record")
aws s3 cp "$record" "s3://my-release-archive/prod-east/luncur-apps/$uid.json"
```

The external client supplies its own credentials (e.g. workload identity or SSO), encryption, retention and upload verification. The record can also be ingested into a SQL/search index if required. Before deleting a Release, verify the archived record and that no Application references its UID; deleting one is not automatic and does not delete the OCI image or external artifacts. If a Release needs to be restored, create a new Release from the archived `spec` and explicitly promote its new UID. An archive upload failure cannot block application reconciliation. This is an operator-driven archive/export workflow, not automatic backup, a durable queue, or a compliance audit guarantee.

## State, availability and isolation

* Namespaced `Application` CRD: desired state, current observed generation, phase, current replica counts, a single bounded Ready condition. Native ReplicaSet retention is bounded to five old revisions. A bounded set of immutable Release resources references external content; no append-only events, logs, file blobs or user tables in etcd.
* One controller per workload namespace, a separate operator namespace, two replicas with a coordination Lease, unique process identity, bounded workers, startup cache sync timeout and per-reconcile timeout. Shared watches filter managed workload objects and suppress status-only edits to the Application. Actual writes check owner UID and resource version; same-name unowned resources are never adopted or removed. Server-side apply doesn't force third-party field ownership. An unchanged desired hash plus live desired-field match skips unnecessary writes; deleted children and drift trigger reconcile or rate-limited retry. The work queue is only a derived cache: restarting reads the API again.
* The manifest runs restricted workloads with service-account token automount disabled; the operator has no Secret read or cluster-admin permission. Keep the system namespace separate from tenants. Application authors are trusted to deploy code and therefore to access Secret/ConfigMap references in their own workload namespace; use separate namespaces for distinct trust boundaries. Use Kubernetes RBAC, quotas and network/admission policies per namespace. Do not bind untrusted users to the operator role. Configure Kubernetes Secret encryption at rest and protect etcd snapshots.
* The install includes a **controller failover mechanism**, not a guarantee of highly available Kubernetes, Gateway, stateful apps or storage. Deploy on an HA Kubernetes cluster (e.g. K3s with three server nodes), with independent worker nodes and reachable external services to survive a node failure. Set a unique Lease name/role and separate RoleBinding for each additional watched namespace. No built-in proxy is running in the native mode: application traffic never passes through the controller.

## Optional tenant provisioning

For new isolated application namespaces, see [native application tenants](native-tenancy.md). The offline tenant bundle generator provides restricted Pod Security, quota and defaults, default-deny network policies, scoped team roles, and a dedicated two-replica operator with its own precreated Lease. It does not modify an existing installation.

## History and large data

| Data | Storage | Native core behavior |
| --- | --- | --- |
| Application desired state/current status | Kubernetes API | Built in |
| Current stdout/stderr | Kubernetes/container runtime | `kubectl logs` |
| Long-term logs | Existing log backend such as Loki or S3-compatible storage | Optional collector, not etcd |
| Security audit | API server audit policy + remote backend / archive | Optional cluster-admin setup |
| Large files/images/build artifacts | Object storage / OCI registry | Digest-pinned Release and bounded artifact references, no blobs in CRD |
| Release archive | External object storage / SQL or search index | Explicit JSON export, no synchronous upload in reconciliation |
| Searchable audit/reporting indexes | External SQL/search backend if required | Not mandatory; not implemented as a built-in query service |

Use [`deploy/native/observability/audit-policy.yaml`](https://github.com/sutantodadang/luncur/blob/main/deploy/native/observability/audit-policy.yaml) as an **example** of metadata-only audit policy for Luncur namespaces. Review/merge with existing cluster policy; do not overwrite broader audit obligations. Set kube-apiserver `--audit-policy-file` and `--audit-log-path=/var/log/kubernetes/audit/audit.log` (or configure its audit webhook). With K3s these are API-server args managed by the cluster administrator. No user passwords, secret data or request bodies are logged by this example. Native Kubernetes authentication and authorization supply the actor identity; this mode has no separate login database.

`fluent-bit-apps.conf` and `fluent-bit-audit.conf` in that directory are optional includes for an existing [Fluent Bit S3 output](https://docs.fluentbit.io/manual/data-pipeline/outputs/s3) collector. Set `LUNCUR_CLUSTER_ID` (unique per cluster), `LUNCUR_LOG_BUCKET`, `LUNCUR_AUDIT_BUCKET` and `AWS_REGION`; use your approved credential provider and encrypted buckets with separately limited IAM roles/prefixes. Adjust paths/namespace filters to match your installation. Application logs are scoped to the two sample namespaces. Include the audit config **only on control-plane machines**, with approved read-only access to the audited file, not on all nodes. A collector must own persistent writable `/var/lib/fluent-bit` per node and access only approved read-only log directories. Logs are compressed and uploaded in batches; positions and upload staging use bounded disk/memory buffering, not the Kubernetes API. These example files are not a Helm installation and require the collector and credentials to be configured by the administrator. Validate a test event in the bucket, storage permissions, retention and retry behavior before relying on the pipeline. Rotation, node disk loss, outages exceeding buffers and oversized records can cause loss; this is not an exactly-once/compliance guarantee. For compliance consider a managed durable audit webhook, immutable retention and verified delivery. Use S3 lifecycle policies for retention; use an index (Loki/search/SQL) only if needed.

## Verify restored external Release artifacts

An authorized storage client can independently retrieve an archived SBOM,
provenance document, log or other Release artifact into a private regular
file. Verify the exact retrieved bytes against a **reviewed live Release
UID** and its immutable SHA-256 reference before using them:

```sh
# Retrieve externally, using your storage client's approved credentials.
# Select the exact URI and reviewed Release UID from the Release spec.
luncur native-release verify-artifact v1 -n team-a --context=staging \
  --release-uid="$REVIEWED_RELEASE_UID" \
  --uri=s3://team-archives/release-v1/sbom.json \
  --file=/private/recovered-sbom.json --max-bytes=1073741824
```

The verifier reads a uniquely matching artifact reference by URI and UID,
hashes the regular file in bounded memory, checks the byte limit and
checksum, and re-reads the Release identity/reference. It neither downloads
artifacts nor accesses a storage credential, performs a Kubernetes write,
prints the file contents, or changes deployment state. The default file
limit is 1 GiB; an explicit limit up to 1 TiB supports large retained
artifacts. The caller must already have Release read permission. Keep the
file and reviewed Release stable through verification. Files that differ,
ambiguous URIs, missing/deleted/recreated Releases and oversized files
fail rather than silently accepting an alternative.

For recovery after loss of a Release record, first independently verify
the metadata archive's provenance and restore the intended immutable
Release using the reviewed recovery workflow. Digest equality verifies
the supplied bytes, not artifact origin, authenticity, object-store
availability/retention, signature policy or application-level recoverability.
Run actual authorized retrieval from the configured registry/object
storage separately; use independent signatures, archive checksums and
retention evidence for audit and disaster recovery.

## Recover declarative workload metadata

A native Application's desired state and its selected immutable Release can
be archived independently of Kubernetes etcd and restored to a new
identity. Use a digest-pinned direct image or a valid UID-pinned Release;
mutable tags are refused for deterministic recovery. For example:

```sh
luncur native-backup export web --context=source -n team-a \
  --cluster-id=source-cluster > web-backup.json
# Review the archive, original Application UID and external checksum.
# Use the publisher's credentials; the default is a server-side dry-run.
luncur native-backup restore-release recovered-v1 --context=recovery -n team-a \
  --archive=web-backup.json --source-uid="$ORIGINAL_APP_UID"
# Repeat with --apply to create the Release and obtain its new UID.
# Use the App approver's credentials to stage, also dry-run by default:
luncur native-backup stage-application web --context=recovery -n team-a \
  --archive=web-backup.json --source-uid="$ORIGINAL_APP_UID" \
  --release=recovered-v1 --release-uid="$RESTORED_RELEASE_UID"
# Repeat with --apply after review.
```

The backup preserves the defined environment reference names, mounts, scaling,
routing and workload configuration and selected Release metadata. It never
reads or exports Secret values, ConfigMap contents, data volumes, user
identities, arbitrary annotations or container images. Archive files are
bounded, versioned and still need encryption, integrity verification,
independent retention and access control. Cross-object snapshots are not
transactional; freeze changes while taking backups.

Restore verifies source identity and matching target Release spec, and
requires an independently provisioned restricted native namespace.
The Release publisher and Application approver remain separate identities;
no new permissions are granted. Creation is dry-run by default and cannot
replace existing objects. The restored Application is **suspended**:
Deployment replicas zero with no HPA, CronJob suspended, no public route.
The desired scaling and routing remain in the archive, not active in the
new cluster. Provision and verify Secret/ConfigMap references, registry
blobs, PVC and database restores, tenant admission, networking and external
services separately. Only then have the authorized owner review and restore
desired scaling/schedule and route, ensuring the old writer is stopped.

This is per-Application metadata recovery, not a complete cluster backup or
a data restore. Validate etcd control-plane recovery, CSI snapshots,
PostgreSQL point-in-time recovery where applicable, registry/object storage
and external audit/log restoration using their supported tools. The native
runtime does not depend on these archive tools.

## Recover CSI filesystem volumes

Use independently installed Kubernetes VolumeSnapshot v1 CRDs, snapshot
controller and a CSI driver that supports snapshots. Luncur does not install
or operate storage controllers. Use an explicit compatible
`VolumeSnapshotClass` with `deletionPolicy: Retain`. First take a
database/application-consistent backup where required, stop writers and
freeze changes to the source PVC/PV and snapshot/storage classes. A driver
snapshot alone is not an application-consistent or off-site backup.

```sh
# Review the exact source PVC UID and driver/PV binding.
kubectl --context=staging -n team-a get pvc data -o jsonpath='{.metadata.uid}'
luncur native-volume snapshot data --context=staging -n team-a \
  --claim-uid="$SOURCE_CLAIM_UID" --name=backup-001 \
  --snapshot-class=retained-csi --confirm-quiesced
# Repeat with --apply after reviewing the dry-run. Keep writers stopped
# through snapshot completion and check the snapshot controller status.
kubectl --context=staging -n team-a wait --for=jsonpath='{.status.readyToUse}'=true \
  volumesnapshot/backup-001 --timeout=10m
kubectl --context=staging -n team-a get volumesnapshot backup-001 -o jsonpath='{.metadata.uid}'
# Create a NEW namespace-local filesystem PVC, never overwrite the original.
luncur native-volume restore backup-001 --context=staging -n team-a \
  --snapshot-uid="$SNAPSHOT_UID" --name=data-restored \
  --storage-class=csi-storage --size=10Gi --access-mode=ReadWriteOnce
# Repeat with --apply after reviewing the dry-run.
```

The snapshot command verifies the live source claim UID, bound CSI PV and
reverse claim reference, filesystem mode, and Retain snapshot class/driver.
The restore command checks both sides of the ready snapshot/content binding,
UID, known restore size, retained policy, explicit filesystem
`sourceVolumeMode`, and matching target StorageClass provisioner. A
snapshot content with unspecified mode is intentionally rejected. No storage
handles, Secret contents, or file contents are emitted. Both commands are
create-only; server dry-run is default. They do not wait for provisioning,
delete volumes/snapshots, adopt ownership, or start workloads. The caller
must already have the required namespace-scoped PVC/VolumeSnapshot
get/create permissions and read access to the relevant cluster-scoped
PV, VolumeSnapshotClass, VolumeSnapshotContent and StorageClass. In
particular, access to snapshot content is a trusted storage-administrator
permission, not a normal team role. No default runtime RBAC changes.

The snapshot/PVC reference is name-based in Kubernetes; UID and
resourceVersion checks are point-in-time guards, not a transaction across
objects. Keep sources/classes frozen and do not delete/recreate snapshots
through provisioning. Confirm the new PVC is Bound (a
WaitForFirstConsumer class may require an isolated test Pod), backed by a
different PV, and verify application-level content and consistency before
activation. Choose capacity and access mode supported by the CSI driver.
This flow intentionally does not enable cross-namespace data sources:
for migration to another namespace or cluster, use an independently
authorized provider-level backup/import or provision a retained snapshot in
the destination namespace through the storage administrator, then restore
it there. Do not bind the same snapshot content to two snapshots.

### Real CSI recovery drill

Run only in an isolated staging cluster, against a snapshot-capable CSI
driver and retained class. The opt-in test allocates a new restricted
namespace, two filesystem volumes and a retained snapshot, writes a
synthetic marker, snapshots the quiesced source, and checks the exact
marker on a distinct restored PV. It does not touch pre-existing data.
It leaves the drill namespace/volumes and retained snapshot for manual
inspection and cleanup, even on failure; retained backend storage may
incur cost. Supply a reviewed digest-pinned non-root shell image with
`sh`, `cat` and `sync` (and CSI support for fsGroup), and an appropriate
capacity. Never point this drill at production.

```sh
KUBECONFIG=/path/to/staging.kubeconfig \
LUNCUR_CSI_E2E=1 LUNCUR_CSI_CONTEXT=staging \
LUNCUR_CSI_STORAGE_CLASS=csi-storage LUNCUR_CSI_SNAPSHOT_CLASS=retained-csi \
LUNCUR_CSI_TEST_IMAGE="$REVIEWED_TEST_IMAGE_DIGEST" LUNCUR_CSI_SIZE=1Gi \
go test -tags e2e ./e2e -run '^TestNativeCSIRecovery$' -count=1 -v -timeout 15m
```

Collect the result together with driver/topology details, restore time and
application-level checks. Clean up only the logged drill namespace and
its retained storage after review, following the storage provider's
retention/deletion procedures. Routine CI compiles this opt-in test but
does not claim a successful CSI restore without an actual driver. This
does not validate database PITR or regional/disaster recovery.

## Native runtime scope and production readiness

The native runtime is opt-in and does not have full parity with the existing
VPS panel/CLI. The existing `luncur up` and `serve` continue to use the
legacy SQLite path. Do not run them as independent replicas against the same
database or advertise the experimental mode as an enterprise SLA.

The native data model supports prebuilt-image web/worker applications,
immutable digest Release promotion and rollback, Kubernetes rolling updates,
HPA, optional Gateway API routes, restart-safe reconciliation and bounded
observed status. Additional opt-in slices include the native Build pipeline
(using an external BuildKit), tenant isolation, protected release promotion
and external retention. The legacy dashboard provides the merged native view
(status, logs, pods and resource usage). Kubernetes authentication, RBAC and
admission remain authoritative.
There is no native control-plane dependency on PostgreSQL, Redis or an
object-storage endpoint. Provision stateful data services outside the control
plane and pass their connection configuration through namespace-local Secrets.

The architecture is intentionally conservative about tenant isolation: a
dedicated pair of controller replicas per tenant, explicit namespace watches,
and bounded work and SSE connections. Its cost grows with the number of
tenant namespaces. Do not infer capacity for thousands of namespaces or
concurrent users from process-level CI. Use workload-based sizing, controlled
separate operator namespaces, quota, API-server limits and monitoring.

### Production acceptance checks

* Deploy Kubernetes itself with supported control-plane quorum and redundant
  worker capacity. Verify node/zone failure, rolling upgrade, eviction and
  recovery of the API server and etcd backup, not just Pod replacement.
* Test Pod Security, RBAC, quota, and real cross-tenant packet isolation
  with your CNI. Configure least-privilege Gateway, DNS and image signature
  policy. Validate OIDC mappings, login/expiry and group revocation using
  production identity infrastructure.
* Verify external build, registry and network failure, backup restore,
  encryption and audit/retention controls using real storage and receiver
  credentials. Rehearse failure and recovery without losing original data.
* Load-test actual concurrent users, API reviews, rollout churn, watches,
  Ingress/Gateway TLS and SSE reconnection with representative resource counts.
  Observe p95/p99, process memory, API throttling, queue depth and errors.
  Results from local/Kind regressions are not a production capacity promise.

### Application disruption and GPU compatibility

Multi-replica web/worker Applications automatically receive a UID-scoped
PodDisruptionBudget with `maxUnavailable: 1`. The HPA minimum, if configured,
determines the replica floor. The operator removes its owned budget before
reducing the floor below two; it never adopts or deletes unrelated budgets.
Upgrade the native operator Role (policy/v1 PodDisruptionBudget access)
before running a binary with this feature, including generated tenant Roles.
PDBs protect voluntary eviction, not node or zone failure.

Set `spec.gpuCount` (1–64) to declare NVIDIA GPU requests and equal limits.
The operator selects the legacy `nvidia` RuntimeClass and
`luncur.dev/gpu=true` node label. The tenant generator defaults
`requests.nvidia.com/gpu` to zero; an administrator may explicitly
grant capacity via `native-tenant render --gpu-quota=N`.
Install and validate the NVIDIA runtime, device plugin, labels and
appropriate GPU image separately. No GPU hardware provisioning or
multi-node training is implied. CI can validate rendered workloads and
quotas without proving GPU execution on real hardware.

### Migrate deliberately

The standalone [legacy migration CLI](native-migration.md) plans and stages
supported Deployments in a distinct namespace, with a reviewed fingerprint,
server-side dry-run and guarded activation/abandonment. The `luncur serve`
runtime separately installs the Application CRD, deploys web/worker/cron apps
to the native runtime by default and auto-migrates live legacy workloads in
their existing namespace (startup plus a periodic sweep) with failure rollback.
Successful migration removes the retired legacy Deployment/CronJob; rollback
uses deploy history to update the native Application. Native web apps support
canary/blue-green policies with weighted Gateway API/Seimbang or Traefik
splitting. See the compatibility audit for remaining model/job and addon
limits.


Do not deploy a native controller to adopt existing legacy Deployments.
Inventory current applications (including image digest, domains, environment
references, volumes, build pipeline and data services), then create equivalent
supported native Applications and Releases in a **new** reviewed namespace.
Migrate secrets via the authorized secret-management workflow and copy data
with application/database-specific export and restore, never by deleting the
original PVC. Test the target deployment, routes, dependencies and rollback
before changing traffic. Keep the legacy source intact until verified cutover
and rollback windows have passed. Existing cron workloads, volumes, add-on
management, advanced traffic rollout behavior, managed domain features and
other legacy functions are not automatically migrated by these CRDs.
Argo/GitOps tools can operate the native CRDs through the Kubernetes API.

## Metrics and observability

The operator and Build controller expose opt-in Prometheus metrics
on `--metrics-address` without affecting reconciliation when the listener is
unavailable. The sample manifests enable port 9090. See [native observability](native-observability.md)
for metric names, cardinality/security rules and optional ServiceMonitor/PrometheusRule resources.

## Optional native build pipeline

For Git-to-image builds with independently provisioned BuildKit, see [native build pipeline](native-build.md). The base operator remains build-independent.

## Native dashboard

The separate native dashboard process and its standalone deployment were
removed. The legacy dashboard shows native Applications, logs, pods and
resource usage; there is no separate migration UI.

### Automated failover verification

The Kind pull-request workflow builds the Luncur binary from the commit under
test and installs the two-replica operator with its real namespace-scoped
RBAC. The HA end-to-end scenario:

* Identifies the current leader via the coordination Lease, deletes its Pod,
  writes a new desired replica count and waits for another live Pod to hold the
  Lease and reconcile the write without replacing the application's Deployment.
* Rolls the operator Deployment and verifies another successful reconcile,
  retaining the original application Deployment UID.

The operator and build operator manifests each protect one replica from
voluntary eviction with a PodDisruptionBudget. A PDB does not prevent
involuntary Pod/node loss, guarantee a zero-downtime rollout or make a
single-node Kubernetes control plane highly available. This CI test exercises
process failover on a disposable cluster; validate control-plane quorum,
worker/node failure, external identity, Gateway and storage failure separately
on the production topology.

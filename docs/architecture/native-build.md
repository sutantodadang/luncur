# Native build pipeline (experimental, opt-in)

The Application/Release operator still requires **no Luncur database, build daemon, Redis, or registry** for image-based workloads. This optional, independently deployable controller adds an immutable Git-to-image pipeline:

```text
Build CRD → Kubernetes Job (restricted buildctl client) → isolated BuildKit
                                                         ↓
                                       Registry ← pushed OCI image
                                        ↑
Build.status.image (digest) → explicit Release → explicit Application promotion
```

The Build controller uses namespace-scoped watches, a shared rate-limited queue and a separate Lease with two replicas. There is no polling loop per build or cross-namespace write. Kubernetes schedules Jobs and tracks their execution; the external BuildKit daemon owns build computation and caches. The application operator and application traffic never depend on it.

## Requirements and trust boundaries

* Install the base operator first (`kubectl apply -k deploy/native`). Kubernetes must support the Job pod replacement policy (v1.34+ recommended) and restricted Pod Security.
* Provision a reachable [remote BuildKit daemon with mutual TLS](https://github.com/moby/buildkit#expose-buildkit-as-a-tcp-service). BuildKit is **not** provisioned by this overlay. Use a dedicated builder, credentials and namespace per mutually trusted team; do not expose its API to arbitrary tenants. Apply network/admission policies, worker limits, cache GC, and node/VM isolation appropriate to the Dockerfiles being built. mTLS authenticates a client; it is not a sandbox or per-tenant authorization mechanism.
* Use a reachable TLS-enabled OCI registry. Scope push credentials to the team's output prefix; the destination and Git host are administrator configuration, not user-supplied flags. Dockerfile execution and pulling external images happen on the trusted BuildKit worker. Restrict builder egress, entitlements, and registry permissions separately.
* The Build controller's authority to create Jobs in the build namespace is sensitive: those Jobs can mount namespace Secrets. Do not place unrelated credentials there or grant untrusted users Job/Pod creation, Pod status updates, Build status updates, or operator RBAC. The Build author should only have narrowly scoped Build CRUD/read access, plus read-only logs if appropriate. Jobs have no Kubernetes API token and the controller has no direct Secret read permission.
* This initial pipeline supports public HTTPS Git, exact 40-character commit SHA, Dockerfile builds, a repo-relative context, and single-image output. Git redirects, arbitrary build arguments, submodule/LFS downloads, and automatic deployment are intentionally not supported. Optional private HTTPS Git requires the dedicated exact-repository configuration below. The source is exported via `git archive` (honors Git export attributes).

## Configure and install

Set the operator and runner images to trusted, digest-pinned images. For a disposable local kind cluster, build and load them:

```sh
docker build -t luncur-native:dev .
docker build -t luncur-native-builder:dev build/native-builder
kind load docker-image luncur-native:dev luncur-native-builder:dev
```

The release workflow publishes `ghcr.io/sutantodadang/luncur-native-builder:<version>` alongside the server and legacy builder. Use a Kustomize overlay to set both images, then replace `--buildkit-address` and `--registry-prefix` in the sample Deployment before enabling it. You may change `--git-host` from github.com to another explicitly approved host. Install the namespace first and create credentials from administrator-managed files:

```sh
kubectl create namespace luncur-builds
kubectl label namespace luncur-builds pod-security.kubernetes.io/enforce=restricted --overwrite
kubectl -n luncur-builds create secret generic luncur-buildkit-client \
  --from-file=ca.pem --from-file=cert.pem --from-file=key.pem
kubectl -n luncur-builds create secret generic luncur-build-registry \
  --type=kubernetes.io/dockerconfigjson --from-file=.dockerconfigjson=/secure/path/config.json
# Apply your configured overlay (deploy/native-build is the example base).
kubectl apply -k deploy/native-build
kubectl -n luncur-native-system rollout status deploy/luncur-native-build
```

Use `--registry-secret=` only for an intentionally anonymous authenticated-by-other-means push. The runner mounts the TLS Secret and optional Docker config read-only. Never put credentials in Build specs. The example destinations ending in `.invalid` must be replaced; the base manifest alone is not a functioning build backend.

## Build and publish

Edit the example Build at `deploy/native-build/examples/build.yaml` to use your actual Git URL, full commit SHA, and repository suffix. Then:

```sh
kubectl apply -f deploy/native-build/examples/build.yaml
kubectl -n luncur-builds get lbuild hello-build -w
kubectl -n luncur-builds logs job/$(kubectl -n luncur-builds get lbuild hello-build -o jsonpath='{.status.jobName}') -f

# Use your own Kubernetes identity, with get Build and create Release in
# the relevant namespaces. No automatic promotion or app mutation.
luncur native-build release hello-build hello-v1 -n luncur-builds --release-namespace luncur-apps
luncur native-release promote hello hello-v1 -n luncur-apps
```

The Build controller accepts the digest only from the successful runner container of an owned Job Pod; it records the repository selected at start so a configuration change cannot mislabel an existing build. Releases refer to digest, not the per-build push tag. Use registry retention policies that keep referenced digests available. Publishing a Release with an existing name fails instead of modifying it. The Release's source Build UID and commit are recorded, but are not a cryptographic attestation.

## Metrics

Pass `--metrics-address=:9090` to expose Prometheus metrics for Build
reconciliations, queue depth, watch errors and build outcomes. The sample
manifests enable this port. See [native observability](native-observability.md).

## Failure and retention

A Build is immutable. The controller first records an attempt in status, then creates a deterministic UID-owned Job. It will not automatically re-create a lost/deleted Job or retry an ambiguous create across failover; create a new Build if necessary. Kubernetes Jobs are not an exactly-once execution guarantee, so pushes must tolerate retry at the infrastructure level. Job failures and missing/invalid digests do not create Releases. The Job uses backoff limit zero, a bounded deadline, and one Pod at a time; the actual BuildKit compute must be separately limited and cancelled/cleaned up by its operator when clients disconnect.

Terminal Build status is persisted before the Job receives a one-hour TTL; Job deletion cannot erase the recorded image. Logs go to stdout/stderr and the optional external [observability collectors](native-operator.md), rather than etcd. Only bounded status/metadata is stored in etcd. Export old Build records to durable storage before deleting them (e.g., `kubectl get lbuild -o json` with an external archival job); automatic archival is not implemented. Job garbage collection is not an external logging guarantee: provision a collector before building and monitor its delivery.

The sample namespace quota allows 200 retained Builds, 50 retained Jobs, and 8 active Pods. Tune these per team along with registry and remote worker capacity; completed Jobs count until cleaned up, so quota exhaustion can fail new Builds. For higher throughput use separate trust-domain namespaces, unique leases, appropriately sized quotas and BuildKit workers. No benchmark, build-farm HA SLA, or zero-loss archival guarantee is implied.

## Submit commits from an external CI trigger

Use your existing Git provider's trusted push workflow or authenticated CI
runner rather than adding a public webhook service to Luncur. Give the runner
a short-lived Kubernetes identity scoped to the Build namespace with only
`get` and `create` on `builds.luncur.dev`. It needs no permission to read
Secrets, create Jobs, publish Releases or mutate Applications.

For a GitHub Actions workflow on pushes to an approved protected branch,
run the following from the trusted runner using a configured kube context
and an administrator-approved repository URL (do not interpolate an
untrusted PR head or arbitrary webhook URL):

```sh
luncur native-build submit --context=ci --namespace=team-builds \
  --git-url=https://github.com/example/demo.git --commit="$GITHUB_SHA" \
  --repository=demo
# Repeat with --apply in the approved push workflow to create.
```

The default performs server-side dry-run. The submitted Build name derives
from a hash of the exact normalized spec and optional attempt identity.
A duplicate event returns the existing UID if the immutable spec and
submission identity match; otherwise it fails closed. No resource is
patched or deleted. Keep the Build record for at least the event-redelivery
window; deleting the record ends this deduplication protection. For a
deliberate retry, choose a new unique `--attempt`; do not automatically
retry a failed/ambiguous build with a different attempt. The external
CI source owns trigger authentication, ordering and event delivery.

The Build operator still independently validates the Git host and all
workload limits. Do not let untrusted PR jobs access this runner identity.
Publish a Release and promote it in separate reviewed steps, using the
publisher and approver identities. Submission is not automatic deployment.

## Private HTTPS repository (optional)

For a private repository, use a dedicated build namespace/controller and an
administrator-issued **read-only, repository-scoped** credential. Store
`username` and `token` in a separate Kubernetes Secret using protected files
or your approved secret manager. Do not embed the credential in a Git URL,
Build spec, CLI argument, CI log, Dockerfile or source archive.

Configure the operator with these additional flags (replace placeholders):

```text
--private-git-url=https://github.com/team/approved-repo.git
--git-credential-secret=team-approved-repo
```

Both flags must be set together, with a distinct Secret from BuildKit and
registry credentials. The operator rejects all other source repositories
in this namespace. The trusted native builder image must support the
private fetch contract: a restricted init container mounts only the work
directory and read-only Git credential, fetches the exact commit over HTTPS,
checks its identity, exports the source and removes the local Git repository.
Its credential helper responds only to the exact configured protocol, host
and path; redirects and credential persistence are disabled. The main
BuildKit client mounts only the source/work, mTLS and optional registry
configuration, never the Git credential. No operator Secret read permission
is added.

Use the exact configured URL in Build or CI submission. This is intentionally
one approved private repository per build trust domain, rather than a
general credential broker. Restrict which identities can submit Build
specs and read logs, rotate/revoke tokens and require TLS plus appropriate
network isolation. Test the actual Git provider and remote BuildKit with
your restricted credential before enabling private builds in production.

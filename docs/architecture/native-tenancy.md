# Native application tenants (experimental)

The native runtime supports a **namespace per trusted workload team**. The
`native-tenant render` command generates a reviewable Kubernetes-native tenant
bundle, with no new service, database, custom tenancy CRD or cluster-wide RBAC.
It does **not** contact the API server or create anything by itself. Use it for
new application namespaces; it does not migrate the legacy Luncur panel,
adopt an existing namespace, provision external infrastructure or configure
a dashboard/identity gateway.

## Provision a tenant

A cluster administrator installs the Application and Release CRDs once and
creates a trusted operator namespace. It must not be available to application
teams. For an existing native installation, reuse its CRDs and trusted
operator namespace; do not reinstall or overwrite existing CRDs blindly.

```sh
kubectl apply -f deploy/native/application-crd.yaml -f deploy/native/release-crd.yaml
kubectl create namespace luncur-native-system --dry-run=client -o yaml | kubectl apply -f -
```

Build and publish a Luncur image containing the native operator and tenant
command. Pin the actual image digest in production. Verify DNS pods first:

```sh
kubectl -n kube-system get pods -l k8s-app=kube-dns
luncur native-tenant render acme-prod \
  --operator-image=registry.example.com/luncur:your-approved-tag \
  --viewer-group=oidc:acme-viewers \
  --writer-group=oidc:acme-operators > acme-prod.yaml
```

Review the namespace name, actual image, exact Kubernetes group mappings,
quota, default resource sizes, network policy and operator resources before
applying. The tenant must be new (not an existing production workload,
shared infrastructure or system namespace). The operator namespace must
already exist. The tenant name is a DNS label of at most 40 characters, so
the per-tenant Deployment/ServiceAccount/Lease name remains short and distinct.
The optional `--operator-namespace` selects another trusted existing namespace.
No group binding is emitted unless the corresponding group is explicitly
supplied; the sample group names are placeholders, not IdP configuration.

```sh
kubectl apply -f acme-prod.yaml
kubectl -n luncur-native-system rollout status deployment/lnt-acme-prod
kubectl -n acme-prod get resourcequota,limitrange,networkpolicy,role,rolebinding
kubectl -n acme-prod get lapp -w
```

Check the actual resulting resources and permissions with `kubectl auth can-i`
using test identities. The CLI does not create Application or Release objects.
Use the existing [native operator](native-operator.md) and
[release](native-operator.md#immutable-releases-and-promotion) workflow.
Commit the reviewed desired-state manifests to GitOps if desired. Do not
manage the mutable holder/renewal fields of the coordination Lease with
GitOps; those fields belong to Kubernetes leader election. Do not run the
default operator or a second independently elected controller against the
same tenant namespace.

## What the bundle installs

| Layer | Default behavior |
| --- | --- |
| Tenant namespace | Pod Security admission restricted enforce, audit and warn; only administrators manage namespace labels. |
| ResourceQuota | Max 25 Applications, 200 Releases, 25 Deployments, 200 ReplicaSets, 25 HPAs, 25 Services, 50 Pods; no NodePort/LoadBalancer Services. Aggregate requests 4 CPU / 4 GiB and limits 20 CPU / 16 GiB. |
| LimitRange | Default container requests 50m CPU / 64 MiB and limits 500m CPU / 256 MiB; max 4 CPU / 4 GiB. |
| Workload network | Default-deny ingress and egress; namespace-local traffic plus explicitly selected DNS pods on TCP/UDP 53. No cross-tenant or Internet egress rule. |
| Viewer | Get/list/watch Applications, Releases and Deployments in the tenant; no mutations, Secret reads or logs. |
| Trusted writer | Viewer permissions plus create/update/patch/delete Applications and create/delete Releases; never write Release specs, Application status, native workloads or policies directly. |
| Operator | Two replicas, one dedicated ServiceAccount and precreated Lease per tenant, scoped Roles and RoleBindings (never ClusterRoles or wildcards). Controller reconciles only the named workload namespace. |
| Availability | Preferred distinct-node placement and PodDisruptionBudget with minAvailable 1. Existing Lease-based leader election. No guaranteed failover SLA. |
| Observability | Separate metrics listener on 9090, default-deny ingress for generated operator Pods; add a narrowly scoped monitoring ingress rule if needed. |

The quota and LimitRange are **starting points**, not performance guarantees.
Edit the reviewed manifest to size the tenant for its actual workloads, HPA
maximum and rolling update surge. Applications may be accepted while their
Pods cannot be scheduled or admitted because of quota; monitor actual status
and Kubernetes events. If an Application's explicit request exceeds the
default corresponding limit, set both request and limit in its spec.
Rollouts can need extra Pods/CPU/memory temporarily. Release retention still
requires external archive/cleanup as in the operator guide.

Each tenant operator uses the existing namespace-scoped reconciliation and
lease contract. The lease is provisioned in the trusted namespace; its
ServiceAccount only gets/updates that exact Lease and cannot create arbitrary
Leases. If an administrator deletes the Lease, restore it before expecting
leader election to recover. The operator cannot read Secret values via the API
or update tenant quotas/policies. Per-tenant operator replicas have a cost
(2 processes per tenant, each requesting 50m CPU and 64 MiB). This is a
deliberate isolation choice, not a measured capacity recommendation for
thousands of tenants.

## Network and trust boundaries

Check [Kubernetes multi-tenancy](https://kubernetes.io/docs/concepts/security/multi-tenancy/)
and [NetworkPolicy](https://kubernetes.io/docs/concepts/services-networking/network-policies/)
guidance. Kubernetes only enforces NetworkPolicy with a supporting CNI;
the generated resources alone do not prove traffic isolation. Verify denial
and intended connectivity with Pods in **two independent tenant namespaces**,
including DNS, cross-tenant Services, external egress, and permitted ingress.
Node-local traffic, host-network components, NAT, DNS and API server behavior
vary with the cluster/CNI; apply any necessary network and node-level
controls. DNS access is not a data-loss prevention mechanism.

The default DNS peer selects CoreDNS pods in the exact `kube-system`
namespace with `k8s-app=kube-dns`. If your DNS installation differs, pass
`--dns-namespace`, `--dns-label-key` and `--dns-label-value`. NodeLocal DNS,
host-network DNS or a different CNI may need a separate administrator-managed
rule. Never replace the DNS rule with an unrestricted namespace or egress
selector just to make resolution work.

The default bundle is **private**, does not enable Gateway API routes, and
blocks ordinary cross-namespace ingress. For a public application, configure
the trusted Gateway, AllowedRoutes and hostname admission first. Opt into
namespace-scoped HTTPRoute reconciliation and narrowly scoped data-plane
ingress when rendering a **new** tenant:

```sh
luncur native-tenant render acme-native \
  --operator-image=registry.example.com/luncur@sha256:REVIEWED_DIGEST \
  --gateway --gateway-pod-namespace=kube-system \
  --gateway-pod-label-key=app.kubernetes.io/name \
  --gateway-pod-label-value=traefik \
  --gateway-backend-port=8080,8443 > acme-native.yaml
```

The namespace, label and ports above are examples; inspect the actual
Gateway **data-plane** Pods and select only the exact required peers and
application **container** ports (not necessarily Service ports). The
renderer adds the operator's namespaced HTTPRoute get/list/watch/create/
patch/delete permissions, the `--gateway` operator flag, an HTTPRoute
quota, and ingress from those matching Gateway Pods on the explicit TCP
ports to native-managed Pods. It creates no Gateway, GatewayClass, listener,
Ingress, public Service, DNS record, certificate or route, and grants no
direct Gateway or HTTPRoute access to team identities. On existing tenants
review changes separately; do not overwrite live bundles blindly.
The CNI and Gateway implementation must support the expected packet path
and policy; host-networked data planes may need administrator review.
Application writers can request routes via Application specs, so enforce
allowed hostnames and Gateway listener namespace policies independently.
Do not grant tenants permission to edit namespace labels, Roles, RoleBindings
or NetworkPolicies. NetworkPolicy rules are additive: other policies in the
namespace may widen network access. Existing policies/roles are not removed.

### Retain a legacy database or addon during migration

The legacy renderer uses a headless `addon-NAME` Service with its exact
`app.kubernetes.io/managed-by=luncur` and `luncur.dev/addon=NAME` selectors.
Existing injected URLs name the addon and its legacy namespace. Do not
disable tenant default-deny or permit all traffic to the legacy namespace.
After staging the target Application (before activation), retrieve the
reviewed Application UID and addon Service UID, then render a policy:

```sh
luncur native-tenant legacy-dependency web --context=prod -n acme-native \
  --uid=REVIEWED_APPLICATION_UID --legacy-namespace=luncur-acme \
  --service=addon-db --service-uid=REVIEWED_SERVICE_UID --port=5432 \
  > web-db-egress.yaml
# Review the YAML and re-render against current identities before creating.
kubectl --context=prod create --dry-run=server -f web-db-egress.yaml
kubectl --context=prod create -f web-db-egress.yaml
```

The renderer reads only the two namespaces, Application and standard
legacy-managed headless Service using the caller's permission; it never
reads Secrets, queries data, changes the legacy namespace or writes any
resource. It refuses selectorless/ExternalName Services, replacement UIDs,
nonstandard selectors, and named or translated ports. It emits one egress
rule from the exact native Application UID to the exact dependency namespace
and legacy addon selector on one TCP port. Its owner reference is the
native Application, so garbage collection can remove the policy with it.
The recorded Service UID/resourceVersion and namespace UIDs are review
evidence, not a live constraint enforced by NetworkPolicy; re-review and
remove obsolete policies before deleting/replacing either dependency.
The tool deliberately does **not** add ingress policies to the addon:
an ingress policy on an otherwise unisolated legacy workload could break
production clients. Review existing dependency ingress policy with its
administrator and verify actual DNS, TCP and authenticated application
connectivity in staging. This preserves access to a retained database,
not database migration, backup verification or removal of legacy ownership.

A writer can deploy arbitrary code and select Secret references within its
own namespace. Treat that writer as trusted for **all workload data in that
namespace**, even if direct Secret API reads are denied. Use distinct
namespaces and narrowly scoped identities for separate trust boundaries,
image signature and registry allowlist admission, trusted image pull
credentials, encrypted secrets, and stronger runtime/node/cluster isolation
for mutually untrusted tenants. Namespace separation is not a sandbox for
arbitrary malicious code. Pod Security, RBAC and quota do not replace a
tenant-specific admission policy or image verification.

Builds are not installed by this command. Keep builds in a separate
restricted namespace with independent registry/BuildKit credentials and
quotas; see [native build](native-build.md). Likewise a team dashboard is
optional: deploy the [team access](native-dashboard-team.md) overlay scoped
to exactly this tenant with a dedicated read-only cache ServiceAccount and
gateway origin. The generated viewer/writer roles cover the application-only
dashboard watch scope. Build readers need separately scoped permissions.
Do not reuse a dashboard watching a different team's namespace or expose a
cluster-wide cache.

## Verification and limitations

Unit tests cover deterministic YAML, validation, quota, NetworkPolicy scope,
RBAC and independent controller identities. The Kind E2E suite validates
generated objects, real Kubernetes authorization, quota admission, LimitRange
defaulting and restricted Pod Security admission in disposable namespaces.
It does not prove network packet isolation (depends on the CNI), production
OIDC behavior, two-replica controller failover, or throughput under load.
Use real two-tenant connectivity and failover tests before production use.
The original native runtime and legacy Luncur installation remain unchanged.

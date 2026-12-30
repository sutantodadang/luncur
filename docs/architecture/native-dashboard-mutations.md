# Native dashboard Application mutations (experimental)

Native team mode is read-only by default. Explicitly opt in to the narrow
Application mutation API after configuring [OIDC gateway and Kubernetes RBAC
team access](native-dashboard-team.md). The legacy panel, local loopback
dashboard, and read-only team deployment do not gain new routes or permissions.

## Enable

Extend your **customized** team overlay with `--enable-mutations`. Example
Kustomize overlays:

```sh
kubectl kustomize deploy/native-dashboard/with-team-mutations
# If native Builds are also installed:
kubectl kustomize deploy/native-dashboard/with-team-mutations-and-builds
```

The examples inherit the team TLS Secret, placeholder host, internal Service,
two replicas, PodDisruptionBudget, and network policy. Supply your real host,
image, gateway, certificate, and identity mappings as in the team access
guide before deploying. There are no additional permissions for the dashboard
ServiceAccount, no public ingress, and no database. The flag is rejected
without authenticated team TLS mode.

Outside Kubernetes, add the flag to the existing team command:

```sh
luncur native-dashboard -n luncur-apps \
  --team-url=https://dashboard.example.com \
  --tls-cert-file=/run/tls/tls.crt --tls-key-file=/run/tls/tls.key \
  --enable-mutations
```

## User permissions and trust boundary

Use a separate namespace Role for the operator group, **in addition** to the
existing team dashboard list/watch reader Role. For example, to enable editing
only the Application named `web` in `luncur-apps`:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: luncur-web-editor
  namespace: luncur-apps
rules:
  - apiGroups: [luncur.dev]
    resources: [applications]
    resourceNames: [web]
    verbs: [get, patch]
  - apiGroups: [luncur.dev]
    resources: [releases]
    verbs: [get]
```

Bind to a **trusted, actual** user/group mapped by Kubernetes (for example
`kubectl -n luncur-apps create rolebinding luncur-web-editors --role=luncur-web-editor --group=oidc:web-editors`).
The example is not auto-applied; no wildcard, ClusterRole, impersonation,
write-capable reader service account, or Secret/ConfigMap API permission is
introduced.

Kubernetes RBAC is not a field-level policy: a user granted `patch` on an
Application can also patch other allowed CRD fields directly with kubectl.
Users who can change a workload image or Secret reference can indirectly read
data mounted in that workload. Treat Application writers as trusted workload
operators in that namespace, and use dedicated namespaces, Pod Security,
admission policies limiting images and referenced objects, quotas and external
secret management to separate untrusted tenants. See Kubernetes
[RBAC good practices](https://kubernetes.io/docs/concepts/security/rbac-good-practices/).

## Supported operations

The Application row's **Manage** control loads the current desired state only
when the caller may get and patch that named resource. The editor provides:

- **Scale:** set fixed replicas 0–1000. Manual scale is rejected if the native
  HPA configuration is present; zero suspends a fixed-replica workload.
- **Environment references:** replace the ordered `configMapRefs` and
  `secretRefs` arrays, including explicitly empty arrays. Up to 32 names of
  each type; duplicate names are rejected. The controller updates the
  Deployment's envFrom declaration. The dashboard does not fetch, display,
  create or change the referenced ConfigMap/Secret values, image pull secrets,
  or restart pods for a content-only change in a backing object. Use the
  Kubernetes API or your external secret/configuration manager for values.
- **Deploy image:** select a direct image, clearing the Release reference
  atomically. A digest-pinned image/Release is recommended; a mutable image tag
  or reusing the same spec does not guarantee a new rollout.
- **Promote / rollback:** select an existing namespace-local immutable Release
  by name **and UID**. The server reads that exact Release with the user's
  identity and rejects a deleted/recreated/terminating target. Moving to an
  older Release rolls back the image, not databases, env or other settings.
  Creating new Applications/Releases, Build submission and destructive actions
  are not yet part of this UI.

Each form shows the corresponding version-guarded kubectl merge patch and a
preview. Saving sends a small JSON request, not a navigation or full-page
refresh. A successful 204 means Kubernetes accepted the spec change, **not**
that a rollout is Ready. Watch/SSE remains the single observed-state source.
The draft lives outside the keyed rows; ordinary live updates do not replace
its controls, and closing the editor restores focus/scroll. A lost team
connection clears the editor as well as the cached resource rows.

## API invariants

- Only team TLS listener with the explicit mutation flag registers
  `GET /api/applications/{name}/mutation` and
  `POST /api/applications/{name}/mutation`. No arbitrary Kubernetes proxy,
  namespace in the request, raw YAML, status update, create, delete or wildcard
  resource operation.
- Exact public HTTPS Host and Origin for POST, JSON-only non-simple content
  type, unknown fields/trailing input rejected, 32 KiB request limit. No
  reliance on forwarded headers or browser-accessible bearer tokens.
- Every request revalidates the team's full watch scope. An editor reads the
  exact resource and reviews its patch permission. The real GET, Release GET
  and PATCH all use the caller's bearer token, on the anonymous
  certificate-verified Kubernetes transport, without redirects or service
  account privilege fallback. Kubernetes RBAC and admission authorize the
  actual PATCH; the review is not an authorization substitute.
- Each POST includes the displayed Application UID and opaque
  resourceVersion. A live GET rejects stale or terminating Applications,
  then the merge patch repeats both preconditions to protect the race
  between GET and PATCH. Unrelated spec/status/metadata fields are untouched.
  Conflicts return 409 without auto-retry; Reload latest is an explicit
  decision to discard the old draft and inspect current spec.
- Eight concurrent mutation requests per dashboard replica; existing
  review admission limits and a 12-second total API work deadline. Upstream
  errors are sanitized, and an uncertain write outcome instructs the user to
  inspect current state before attempting another write. No cross-replica
  mutex or synthetic optimistic cache update.
- The API server sees the actual user and can audit PATCH requests when
  Kubernetes audit logging is enabled. Configure metadata-level audit policy
  for the Luncur CRDs and an external log sink; this feature does not itself
  persist audit history. Avoid logging request bodies or bearer tokens.

Production IdP behavior, admission policy for your tenants, and throughput
under real contention require separate validation.

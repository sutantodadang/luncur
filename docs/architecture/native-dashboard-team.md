# Native dashboard team access (experimental)

The optional team mode delegates login to an existing OIDC identity gateway and
authentication/authorization to the Kubernetes API server. It does **not**
implement its own OIDC provider, user database, browser session store, or
role engine. Local loopback mode remains unchanged.

```text
Browser (HTTPS, gateway session cookie)
      |
OIDC gateway (e.g. OAuth2 Proxy, corporate IdP)
      | HTTPS, user ID token as Authorization: Bearer, original Host
Luncur dashboard replicas (read-only)
      |                  |
      | user token       | separate read-only ServiceAccount
      | SSR + SSAR       | shared LIST/WATCH
      v                  v
             Kubernetes API
```

## Identity and authorization

Configure the Kubernetes API server to authenticate your IdP's signed ID tokens,
including the correct issuer, audience/client ID, username mapping, and groups.
See [Kubernetes authentication](https://kubernetes.io/docs/reference/access-authn-authz/authentication/).
Use short-lived tokens and secure claim prefixes (for example `oidc:` for
groups); never map arbitrary external identities to reserved system groups.
For a managed cluster, use its supported OIDC authentication integration.

The gateway obtains a token the **Kubernetes API** accepts; a web-app-only
token with the wrong audience will be denied. Luncur forwards the bearer token
to the configured, certificate-verified API server for a
[SelfSubjectReview](https://kubernetes.io/docs/reference/access-authn-authz/authentication/#self-subject-review)
and a [SelfSubjectAccessReview](https://kubernetes.io/docs/reference/kubernetes-api/definitions/self-subject-access-review-v1-authorization/)
for each LIST and WATCH permission. The Kubernetes `system:basic-user`
ClusterRole normally grants authenticated users access to these self-reviews.
No impersonation, TokenReview, SubjectAccessReview, ClusterRoleBinding,
local password store, or privilege elevation is required by Luncur.

Each dashboard instance is a **fixed namespace scope**: an application namespace
and optionally a build namespace. Users must have unrestricted list and watch on
Applications, Releases, Deployments and, if configured, Builds in their respective
namespaces. Permission to a single resource name, only GET, or a subset of the scope
is insufficient; there is no partial snapshot. Use separate dashboard deployments
for independent teams/namespaces until a multi-namespace workspace is implemented.
Kubernetes labels and projection are display filters, not RBAC boundaries.

Bind your actual mapped OIDC group to the existing namespace Role; do not bind
`system:authenticated` or a wildcard. For example, after installing the dashboard,
with the appropriate group name:

```sh
kubectl -n luncur-apps create rolebinding luncur-team-readers \
  --role=luncur-native-dashboard --group=oidc:luncur-readers
# Only if the matching Build scope is enabled:
kubectl -n luncur-builds create rolebinding luncur-team-readers \
  --role=luncur-native-dashboard --group=oidc:luncur-readers
```

These grant LIST/WATCH of the Kubernetes resources, not just projected dashboard
fields. Deployment specs and Application specs may contain sensitive information
to those users; namespace separation and secret-reference discipline still matter.
Do not grant these permissions to untrusted tenants in a shared namespace.

## Install an internal TLS upstream

Use an organization-specific Kustomize overlay configuring the image, public
hostname (both `--team-url` and HTTP probe Host headers), and identity-gateway
namespace/pod selector. The example uses the intentionally invalid domain
`dashboard.example.invalid`. Provision a TLS Secret named
`luncur-dashboard-tls` in `luncur-native-system` before applying the overlay;
the certificate must validate for the gateway's upstream DNS name, typically
`luncur-native-dashboard.luncur-native-system.svc.cluster.local`. The gateway
must trust the issuing CA. Restart the Deployment when rotating that Secret;
Luncur loads the TLS keypair on startup.

```sh
# Install native operator/CRDs first; set the built/published image and
# the real URL, probe hosts and gateway selectors before deploying.
kubectl kustomize deploy/native-dashboard/with-team-auth
# Or include native Builds (install deploy/native-build first):
kubectl kustomize deploy/native-dashboard/with-team-auth-and-builds
# Apply your customized overlay, not the placeholder example.
kubectl apply -k path/to/your-team-overlay
```

The example defines a ClusterIP Service, two replicas, PodDisruptionBudget
and an ingress NetworkPolicy allowing only the configured identity gateway.
It exposes no public ingress or LoadBalancer. A CNI implementing NetworkPolicy
is required for network-level isolation. The base reader has no API permission
to fetch Secrets or write workloads; mounting the TLS Secret does not change that.
HTTPS probes only reveal process/watch readiness; application content still
requires a bearer token.

To run outside Kubernetes using a dedicated read-only kubeconfig:
```sh
luncur native-dashboard -n luncur-apps \
  --team-url=https://dashboard.example.com \
  --tls-cert-file=/run/tls/tls.crt --tls-key-file=/run/tls/tls.key
```
Team mode explicitly opens an authenticated TLS listener on port 8080 (configurable).
Without `--team-url`, TLS flags are rejected and the original loopback-only
HTTP mode remains the default. Insecure Kubernetes API transport is rejected.

## OIDC gateway configuration

Use your existing gateway, or an OAuth2 Proxy deployment running in the
`luncur-identity` namespace with the expected pod label. See
[OAuth2 Proxy configuration](https://oauth2-proxy.github.io/oauth2-proxy/configuration/overview/).
For a direct reverse-proxy setup, the important arguments are:

```text
--provider=oidc
--oidc-issuer-url=https://id.example.com/realms/company
--client-id=<client-ID-also-accepted-by-the-Kubernetes-API>
--redirect-url=https://dashboard.example.com/oauth2/callback
--upstream=https://luncur-native-dashboard.luncur-native-system.svc.cluster.local:8080
--pass-authorization-header=true
--pass-host-header=true
--pass-basic-auth=false
--pass-user-headers=false
--cookie-secure=true
--cookie-httponly=true
--code-challenge-method=S256
```

Supply client and cookie secrets through the gateway's Secret/configuration, not
in Git or command history. Configure the OIDC provider's registered redirect
URL, appropriate scopes/groups and allowed accounts, and the gateway's token
refresh/session policy. If using the gateway's encrypted cookie session store,
replicas must share the same cookie secret and settings; no Redis is mandated
by Luncur. Large issuer tokens/cookies may require a gateway-specific session
store. TLS is required from browser to gateway and gateway to dashboard;
do not disable upstream certificate validation. Preserve the original public
Host and replace unsolicited Authorization/identity headers with the gateway's
authenticated ID token. Do not cache protected responses. Configure all proxies
for SSE streaming (disable buffering, retain streaming responses and use a
timeout longer than the 15-second heartbeat). No wildcard CORS is needed.

The browser never gets the bearer token from Luncur or sets it in JS; the
gateway handles the login/cookie and supplies Authorization on every new SSE
request. Luncur trusts neither forwarded identity headers nor forwarded host/proto.
The backend accepts other valid Kubernetes bearer credentials as well, if they
pass the same authorization checks. Restrict network access for the upstream as
shown; this is not an OIDC-only token validator.

## Revocation, HA and limits

The same shared cache and per-browser SSE stream from local mode are used.
A stream is admitted only after its user's Kubernetes self-reviews succeed; the
authorization lease is renewed on a randomized 25–30 second interval (before further resource events). This spreads periodic review load without extending the 30-second maximum. Concurrent reviews of the exact same bearer token and fixed scope on a replica share only the in-flight result, with bounded waiters. Completed results are never cached, different credentials are never coalesced, and the next request performs a fresh Kubernetes review; errors or cancellation fail closed.
A denied, expired, unauthenticated, or failed review terminates the stream.
The browser immediately clears resource data upon access loss/disconnection and
on pagehide, then reconnects to a fresh snapshot if authorization succeeds.
Reload to sign in again if the gateway session has expired. Previously viewed
data cannot be retroactively recalled.

RBAC changes are observed at the next successful review, subject to Kubernetes
RBAC propagation; a revoked RoleBinding does not instantly terminate a stream.
An OIDC group claim may remain valid until its ID token expires. An IdP logout
alone is not necessarily ID token revocation: use short-lived tokens and gateway
session policies. The lease has a bounded eight-second review timeout; API
outage fails closed. Streams keep the original bearer for their lifetime;
reconnection obtains the gateway's current token without a shared Luncur session.
Two replicas can serve different clients without sticky sessions or a broker.

The API does one self-identity review plus two permission reviews per configured
resource (7 or 9 API requests per lease). Authorization work is limited to 16
concurrent review sequences per replica, with an immediate 503 under overload.
Tune the existing SSE client limit and monitor API-server request load; no
high-traffic or HA SLA is asserted without benchmarks. Reader and team-mode
RBAC checks use independent credentials and TLS transports. The gateway/IdP and
Kubernetes are external availability dependencies.

The native dashboard remains read-only by default. For explicit Application edits, see [native dashboard mutations](native-dashboard-mutations.md). The watch-reader identity never performs actions on a user's behalf. Secret value access and audit retention remain separate.

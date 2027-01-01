# Migrate Traefik to Seimbang

Luncur now provides an operator-run migration for supported single-node K3s
installs. Migration runs from the VPS CLI because the panel can be unreachable
during the same-IP port handoff. `luncur up` still preserves the installed
gateway provider; it does not perform this cutover.

## Supported scope

Preflight accepts one K3s node, Gateway API v1.6.0, the `builtin` certificate
provider, a Traefik `LoadBalancer` Service with a public IP, and Luncur-managed
Ingress resources that convert to standard Gateway API HTTPRoutes. Wildcard
hosts, unsupported Ingress annotations, Traefik `IngressRoute`, `Middleware`,
`TraefikService`, external Ingresses, `valuesSecrets`, and other certificate
providers block execution. Existing `seimbang-system`, Gateway, HTTPRoute, or
TLS-access RBAC name collisions also block execution. Resolve each blocker
before scheduling migration.

The migration retains original Ingress resources and TLS Secrets for rollback.
Traefik-specific middleware, plugins, custom certificate stores, multi-node
clusters, and second-IP or zero-downtime cutovers are not supported.

## Prepare

1. Back up the Luncur database and K3s state. Verify database and TLS Secret
   recovery. Keep DNS A/AAAA records pointed at the current VPS address.
2. Upgrade Luncur with the migration-capable release while Traefik remains the
   active provider. Confirm `luncur up` completed and the Deployment image
   matches this CLI release.
3. Run commands from an SSH session on the K3s VPS as an account with access to
   `/etc/rancher/k3s/k3s.yaml`, Helm, and the Luncur K3s resources.
4. Run the dry-run preflight and review every host, route count, TLS Secret
   name, and blocker:

   ```sh
   sudo luncur gateway migrate
   ```

Dry run makes no cluster changes. Do not proceed if any blocker appears or if
the public hostnames do not match the intended production routes.

## Execute same-IP cutover

This procedure causes a short public HTTP/HTTPS outage while K3s releases
ports 80/443 from Traefik and assigns them to Seimbang. Install Helm on the VPS
before execution; read-only dry-run does not need Helm. Start during a planned
maintenance window. Keep the SSH session open. Do not start from the web UI.

```sh
sudo luncur gateway migrate --execute --approve-downtime
```

Luncur writes a private rollback snapshot under
`/var/lib/luncur/gateway-migration` (directory mode `0700`, file mode `0600`),
stages Seimbang as ClusterIP, waits for Gateway and HTTPRoute readiness, moves
the ServiceLB port owner, switches Luncur to Seimbang, then probes each
concrete host/path over HTTP and configured HTTPS. It retries transient probe
errors and status mismatches for up to 30 seconds total, then compares response
status codes with the Traefik baseline. Kubernetes readiness waits share a
10-minute deadline; each Helm stage has its own 5-minute timeout. Rollback has
an 8-minute deadline to cover Helm's 5-minute uninstall timeout and Kubernetes
restoration waits. Ctrl-C or SIGTERM cancels the attempt and starts automatic
rollback after any in-progress Helm command returns. Rollout timeout errors
include observed and ready replica counts to help diagnose failed Luncur
startup. Luncur does not copy Kubernetes Secret data. The Traefik
HelmChartConfig is retained in the protected snapshot, including its
`valuesContent`; keep that file private in case inline values contain
credentials.

Any execution failure triggers automatic rollback. The command reports whether
rollback completed. If automatic rollback fails, keep SSH open, inspect the
reported error, then run:

```sh
sudo luncur gateway rollback
```

Rollback removes Seimbang first to release public ports, restores Traefik's
HelmChartConfig and Luncur provider, and deletes migration-created Gateway and
HTTPRoute resources. It probes routes against saved Traefik status codes before
reporting success. It retains original Ingresses and TLS Secrets. If
Seimbang cannot be uninstalled, rollback stops before restoring Traefik to
avoid two gateways competing for host ports.

After successful cutover, keep the snapshot and original Ingresses through the
observation window. Verify panel login, each public app, HTTP-to-HTTPS behavior,
certificate validity, and Luncur health before considering rollback artifacts
for cleanup.

## Verification evidence

Unit tests cover planning, same-IP operation ordering, status probes, snapshot
protection, and automatic rollback after injected failures. A gated migration
test ran locally with k3d v5-dev and disposable K3s `v1.32.5+k3s1`. It
exercised K3s Traefik, the pinned Seimbang chart, HTTP/HTTPS host routes,
same-IP ServiceLB handoff, manual rollback, injected post-cutover probe
failure, automatic rollback, and restored Traefik probes. CI E2E skips this
gated test unless `LUNCUR_K3S_MIGRATION_TEST=1` is explicitly set; standard CI
E2E does not claim this migration coverage.

A production migration completed on 2026-12-15 with Luncur v0.9.3 on a
single-node K3s installation. Preflight converted 11 Luncur Ingresses into 11
HTTPRoutes. The CLI saved 19 HTTP/HTTPS baseline probe statuses, completed the
same-IP ServiceLB handoff, switched Luncur to Seimbang, and reported migration
complete after all probe statuses matched their Traefik baselines. Post-cutover
checks showed Luncur `1/1` Ready, Seimbang's public Gateway programmed, and all
11 HTTPRoutes accepted, resolved, and programmed. A direct-origin HTTPS probe
also returned the same redirect status observed before cutover. The protected
rollback snapshot and original Ingresses remain available.

An earlier v0.9.2 production attempt reached cutover but Luncur did not become
ready; rollback restored Traefik. The v0.9.3 attempt completed after adding
bounded startup Kubernetes operations and diagnostics.

Production evidence is limited to this installation and the checks described
above. It does not establish long-term uptime, manual user journeys through
every application, ACME renewal, or future certificate renewal behavior. Keep
the snapshot and original Ingresses through the observation window. Verify
panel login, each public app, HTTP-to-HTTPS behavior, and certificate validity
before considering rollback artifacts for cleanup.

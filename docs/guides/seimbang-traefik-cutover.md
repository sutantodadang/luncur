# Traefik to Seimbang cutover design

This is a separate, operator-reviewed migration design. Fresh-install default
does not migrate an existing Luncur installation. `luncur up` preserves the
gateway provider recorded by the installation, and rejects a request to change
it. Do not edit the Luncur database to bypass that guard.

## Current support boundary

The Seimbang v0.1.3 chart uses Gateway API v1.6.0 and requires ports 80 and
443. Luncur deploys one Seimbang proxy/controller replica and one advertised
`--ip`. The installer does not translate arbitrary Traefik `IngressRoute`,
`Middleware`, plugin, or certificate-store objects into Gateway API resources.
There is no supported in-place provider migration command today.

Until an explicit migration feature and its tests exist, keep existing
Traefik installations on Traefik. Do not run `luncur up --gateway-provider
seimbang` against their existing database and treat a refusal as expected
protection, not a failed repair.

## Migration preparation

1. Record Luncur version, K3s version, gateway provider, advertised IPs,
   ServiceLB ownership, DNS records and TTLs, app and panel domains, protected
   forwards, canary state, certificate provider, and all Traefik-specific
   resources.
2. Back up the Luncur database, K3s manifests, relevant TLS Secrets, DNS state,
   and certificate-provider configuration. Protect backups as secrets. Prove
   that the Luncur database and required TLS Secrets can be restored.
3. Classify each route. Standard host/path/service routes can be represented by
   Gateway API. Map each Traefik-only middleware, plugin, or policy explicitly;
   stop if any required behavior has no tested equivalent.
4. Check whether Seimbang can run on a second address or external LoadBalancer
   while Traefik stays live. Both gateways cannot own the same host ports on the
   same node at once. If no parallel address exists, plan an outage window and
   a tested restoration of the old Traefik ServiceLB before scheduling work.

## Staged validation

Use a separate disposable Luncur installation, database, and cluster. Never
change the live installation during this phase.

- Install Seimbang v0.1.3 with Gateway API v1.6.0. Verify GatewayClass
  Accepted and Gateway Programmed conditions.
- Recreate representative public and panel apps, a protected forward, internal
  private app, and canary. Verify HTTP, HTTPS, host/path routing, private
  reachability, canary 0/10/50/100 percent, promote, abort, and rollback.
- Exercise the selected certificate provider. Verify challenge routing,
  Secret attachment, renewal/rotation, SAN, and expiry. Use staging ACME first.
- Verify route withdrawal during app removal, `luncur doctor`, restart/repair,
  and recovery after one gateway pod or worker is lost.
- Capture exact Seimbang, chart, Luncur, K3s, and Gateway API versions plus
  check results and known limits. Do not proceed on a failed or untested
  Traefik-specific behavior.

## Cutover and rollback design

A future migration implementation should support a parallel gateway address.
Validate it first, lower DNS TTL ahead of the window, then move the external
LoadBalancer or DNS A/AAAA records to Seimbang. Keep the Traefik deployment,
configuration, database backup, Secrets, and previous DNS values intact through
the observation period. Monitor Gateway conditions, panel and app probes,
certificate state, and logs. Revert the LoadBalancer or DNS records and restore
Traefik if any route, TLS, or health check fails.

If there is no second address, migration requires an explicitly approved
maintenance procedure: stop Traefik ServiceLB, install and verify Seimbang,
then restore Traefik and its previous configuration if verification fails.
That same-address procedure is not automated or validated by this release and
must not be represented as zero-downtime migration.

## Verification status

Fresh Seimbang install, repair, route/canary behavior, worker loss, public
staging ACME, DNS-01 wildcard, and cert-manager staging issuance/rotation have
separate disposable-cluster evidence. Tests also verify that changing provider
on an existing Luncur installation is rejected. A live Traefik-to-Seimbang
cutover and rollback have not been run; they remain a separate migration gate.

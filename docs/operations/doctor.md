# Doctor / diagnostics

`luncur doctor` runs nine health checks against your install in one request
and prints a table — use it to sanity-check a fresh install, before an
upgrade, or as a heartbeat you wire into cron.

```sh
luncur doctor   # admin only
```

```
CHECK          STATUS  DETAIL
database       ok      reachable
kubernetes     ok      1 node(s) ready
registry       ok      3 repositories
builds         ok      no stuck builds
ingress        ok      1/1 Seimbang pod(s) ready
certificates   ok      2 domain(s), none failing
smtp           warn    not configured — invite emails disabled
notifications  warn    not configured
backups        warn    scheduled backups off
version        ok      client v0.5.0 == server v0.5.0
```

## What each check means

- **database** — the SQLite connection is reachable.
- **kubernetes** — every node's `Ready` condition is true; fails outright if no kubeconfig was ever wired up.
- **registry** — the embedded registry answers its catalog endpoint.
- **builds** — no deployment has been stuck in `building` for over 30 minutes (a sign the builder Job died or the builder image is missing).
- **ingress** — at least one pod for the installed gateway provider is ready:
  Seimbang in `seimbang-system`, or Traefik in `kube-system`.
- **certificates** — no custom domain is stuck in `cert_status = failed` (the hostname is named; the underlying ACME error text is never printed here — see `luncur domain list` for that).
- **smtp**, **notifications**, **backups** — whether the corresponding setting (`smtp_host`, `notify_url`, `backup_schedule`) is configured; these only ever warn, never fail.
- **version** — added client-side: compares the CLI binary's version against the server's, since a stale CLI against a newer server (or vice versa) is a common source of confusing behavior.

## Exit codes

Exit code is `0` when every check is `ok` or `warn`, and `1` if any check
`fail`s — safe to wire into cron or an uptime check. Each check runs
independently with its own 5-second timeout, so one wedged dependency never
blocks the rest.

**Related:** [Disaster recovery](disaster-recovery.md) · [Settings](../reference/settings.md) · [Build pipeline](../reference/build-pipeline.md)

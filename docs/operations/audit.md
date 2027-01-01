# Audit log

luncur logs every mutation — who did what, when — so you can answer "who
deployed this" or "who changed that setting" after the fact. Run `luncur
audit` to see recent activity, or browse the same log in the web UI.

```sh
luncur audit                              # recent rows: ID, TIME, USER, ACTION, TARGET
luncur audit --user alice@example.com     # filter by exact user
luncur audit --contains apps              # filter by substring on action/target
```

Admins can also browse the log at `/ui/audit`.

## What gets logged

Every successful mutating request records one row: who (email), which route,
the request path, and when. This covers the API, the web UI (session +
CSRF-checked form posts), logins, and webhook-triggered deploys (recorded
under the `webhook` user). Failed and read-only (GET) requests are never
recorded. Secret values are never stored, and routes whose path carries a
secret — like `DELETE /v1/invites/{token}` — record the route pattern
instead of the raw path, so the token itself never lands in the log.

## Retention

Rows are pruned opportunistically after each recorded mutation, keeping
`audit_retention_days` (default 90) worth of history; set it to `0` to keep
every row forever:

```sh
luncur config set audit_retention_days 30
```

## Storage boundary

Audit persistence is a small domain package under `internal/audit`:

- `repositories.AuditRepository` owns append/list/prune persistence. The default
  `SQLiteAuditRepository` uses the existing `audit_log` table.
- `services.AuditService` owns recording and retention policy (including the
  default 90-day/`0` keep-forever rules). A mutation still succeeds if audit
  persistence fails; the error is logged and the request is not rolled back.
- `routers` owns `/v1/audit`, `/ui/audit` and the mutation middleware. A
  client disconnect does not cancel the bounded audit write.

Pass a custom `repositories.AuditRepository` through `server.Deps.AuditRepository`
to use an external durable audit backend without enabling SQLite audit storage.
List responses stay paginated (max 200 rows per API page, 50 per UI page) and
newest-first regardless of provider.

## External export

Pass `--audit-export-url=https://collector.internal/audit` to `luncur serve`
to POST each accepted audit record to a trusted collector as JSON
(`user_email`, `action`, `target`). Local persistence still happens first; the
export is asynchronous and never blocks or fails the mutation. At most four
exports run concurrently, each retries three times with backoff and a 5-second
total timeout, and excess exports are dropped and logged instead of queuing
without bound. The URL must be HTTP(S) with no userinfo; put authentication,
TLS verification and durable retention on the collector side. Never configure
an endpoint that records request bodies or credentials.

**Related:** [Settings](../reference/settings.md) · [Security](../reference/security.md)

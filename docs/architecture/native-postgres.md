# Optional native PostgreSQL add-on (experimental)

Luncur does not run PostgreSQL for native control-plane state. Application
teams can use a managed external PostgreSQL service, or install an independent
[CloudNativePG](https://cloudnative-pg.io/docs/) operator and use the
`native-postgres` renderer. The renderer does not install an operator,
provision credentials, run any API request, or add a daemon to Luncur.

The manifest contract targets CloudNativePG 1.28's `postgresql.cnpg.io/v1`
API and the [Barman Cloud CNPG-I plugin](https://cloudnative-pg.io/plugin-barman-cloud/docs/usage/)
for external WAL archiving and backups. An administrator must install a
supported, compatible CNPG/operator/plugin version and CSI storage driver
separately, and maintain their own release/security updates. No Barman plugin
is necessary for an unbacked database.

## Create a database

Use a Kubernetes namespace sized for database workloads and an explicit CSI
storage class with durable, independently provisioned volumes. CNPG compatible
images must be pinned by version tag **and digest** so the operator can identify
the PostgreSQL major version and deploy immutable content. Replace the image
placeholder below with your verified image reference.

```sh
luncur native-postgres render orders -n acme-db \
  --image='registry.example.com/cnpg-postgresql:18.1@sha256:<actual-digest>' \
  --storage-class=fast-csi --storage=20Gi > postgres.yaml
kubectl apply -f postgres.yaml
kubectl -n acme-db get cluster orders
```

The default is one PostgreSQL instance for small installations (not HA),
a non-superuser application database/owner and no public LoadBalancer,
credentials embedded in YAML, or Luncur-managed storage. CNPG manages the
database Pods, PVCs, internal Services and application credentials. The
application database and owner default to `app`. Use the generated
`orders-rw.acme-db.svc` primary service; obtain credentials from CNPG's
application Secret through your trusted secret-management workflow. Native
Applications support same-namespace Secret references; for different
namespaces use a narrowly scoped external-secrets workflow rather than
granting all teams access to the database namespace.

For an HA data plane, append `--instances=3`. Required pod anti-affinity
places PostgreSQL replicas on different nodes; at least three eligible nodes
and suitable storage are needed, otherwise replicas can remain Pending.
Replication is asynchronous by default and recent transactions may be lost
during failover. Optional `--synchronous` requires acknowledgement by one
standby and may block commits if no standby is available, increasing network
latency. This is a durability/availability tradeoff, not a blanket RPO or SLA.

Review database resource requests/limits, PostgreSQL settings, backup I/O
and storage capacity independently. The application tenant quota/NetworkPolicy
defaults are not a production PostgreSQL policy: provide the CNPG operator,
replication, backup, DNS and application traffic permissions required by your
environment. Do not expose PostgreSQL publicly. CNPG and the storage/identity
providers remain outside Luncur's HA control-plane path.

## External WAL archive and scheduled backup

Provision a Barman `ObjectStore` in the database's namespace, with an
independent bucket/prefix, credentials or workload identity, encryption,
retention and network policy. The renderer deliberately does not generate
cloud credentials or an ObjectStore. Configure it according to the plugin
provider documentation, then add `--backup-store=orders-backups` to the
new cluster command. This enables the Barman WAL archiver, plus a daily
ScheduledBackup (immediate first backup). `--backup-hour` and
`--backup-minute` select the daily six-field CNPG schedule; check the
operator's scheduler timezone. Backup objects are not owned by the schedule,
so plan their metadata retention separately from external backup retention.

For a manual backup of an existing cluster using the Barman plugin:

```sh
luncur native-postgres backup orders-before-upgrade orders -n acme-db | kubectl create -f -
kubectl -n acme-db get backup orders-before-upgrade -w
```

A Backup object being admitted is not proof that the backup has completed.
Alert on failed/stale backups and WAL archiving lag. Verify backup health and
perform regular restore drills.

## Restore to a different new cluster

Physical recovery requires a compatible PostgreSQL major version, completed
base backup and the required WAL files. Provision a read-only recovery
ObjectStore pointing to the existing archive; use a **different** ObjectStore
with a new bucket/prefix for the restored cluster's future backups. Distinct
ObjectStore names alone do not guarantee different storage destinations;
review the actual object-store configuration before recovery.

```sh
luncur native-postgres render orders-recovered -n acme-db \
  --image='registry.example.com/cnpg-postgresql:18.1@sha256:<actual-digest>' \
  --storage-class=fast-csi --storage=20Gi --instances=3 \
  --restore-store=orders-recovery-readonly --restore-server=orders \
  --restore-time=2026-12-01T00:00:00Z > recovery.yaml
kubectl create -f recovery.yaml
```

Omit `--restore-time` for full recovery using available WAL. The provided
timestamp must be RFC3339, with explicit timezone. Choose a correct target
based on backup/WAL history; the renderer does not inspect the backup store.
If no new backup store is provided, the restored manifest does not enable
WAL archiving to the source. Do not apply a recovery manifest over an existing
cluster, replace its PVCs, or switch application traffic until verification is
complete. Match the original database and owner, verify the new credentials,
data and read/write behavior, and cut over the application explicitly.
Luncur never automatically deletes or migrates the original database.

## Verification

Unit tests cover lightweight/replicated generation, synchronous safety,
backup/recovery isolation and invalid inputs. PR CI validates generated
Cluster, Backup and ScheduledBackup manifests against CloudNativePG v1.28.1's
actual upstream CRD schemas, pinned by commit and blob identity, using
server-side dry runs. It does not run a database operator, test plugin
webhooks, authenticate external backups or perform a live restore.
Production readiness additionally requires an actual compatible CNPG
operator, multi-node failover and a backup/restore drill with your CSI and
object storage. No database or credentials are required for native Luncur.

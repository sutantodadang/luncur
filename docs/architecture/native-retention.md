# External retention integration (experimental)

Native Luncur keeps bounded desired/observed state in Kubernetes, not history
or large binary objects in etcd. The optional `native-retention` and
`native-release export-all` commands provide an external retention path
without adding a database, collector, network listener or persistent volume
to the Luncur control plane. External systems remain independent: install,
secure and size only the integrations you need.

## Kubernetes audit metadata

```sh
luncur native-retention audit acme-prod > audit-policy-fragment.yaml
```

This prints a Kubernetes API server
[audit policy](https://kubernetes.io/docs/tasks/debug/debug-cluster/audit/),
**not** a resource that can be applied with kubectl. Review and merge the
scoped Metadata rules into the cluster administrator's existing policy, ahead
of conflicting or catch-all rules. Do not replace a cluster-wide compliance
policy with the sample's final None rule. It targets writes to Luncur desired
state, selected namespace security resources and named release-gate policies.
No request/response bodies are recorded by these rules; user identities,
source IPs, resource names and URLs are still sensitive. Kubernetes audit
events are not the same as ordinary Kubernetes Events.

Configure the API-server/native managed-service audit backend independently,
including log rotation, encryption, retention, monitoring and access controls.
For self-managed clusters, the collector example below expects a mounted
`/var/log/kubernetes/audit/audit.log` on the control-plane host. Managed
Kubernetes providers often deliver audit events through their own service;
use their export mechanism instead. Validate that expected successful and
denied actions produce audit events. Audit policy alone does not guarantee
durable delivery or comprehensive compliance; it also has API-server overhead.

## Export workload or audit logs to a trusted external OTLP backend

Example for **one** workload namespace:

```sh
luncur native-retention collector -n acme-prod \
  --endpoint=https://logs.example.com/otlp > workload-collector.yaml
```

Separate administrator-only audit pipeline:

```sh
luncur native-retention collector --audit \
  --endpoint=https://audit.example.com/otlp > audit-collector.yaml
```

Load the generated config into your trusted
[OpenTelemetry Collector Contrib](https://opentelemetry.io/docs/collector/configuration/)
distribution with the filelog, file_storage, memory_limiter, batch and OTLP
HTTP components. The endpoint is the base HTTPS URL; the exporter appends its
logs path. Inject `LUNCUR_RETENTION_TOKEN` from a secret or secret manager
into the collector, never into the generated YAML. Use a different token,
backend tenant, write policy and restricted agent for audit and workload
logs. The backend must enforce authentication, authorization and retention;
a file glob or namespace label alone is not a security boundary.

The workload collector is normally a node-level DaemonSet placed in a trusted
operator namespace, with its own read-only mount of `/var/log/pods`.
Do not grant arbitrary application teams access to the agent or raw node log
files. The audit pipeline runs only on appropriate control-plane hosts with
read-only audit-file access. Neither renderer installs a privileged agent or
changes host permissions. Configure the runtime environment for the actual
container/OS log paths, required permissions, network routes and TLS trust.
The parser extracts container metadata from Kubernetes log file paths without
needing a broad Kubernetes API watch.

Provide a persistent writable, capacity-limited directory on each collector
node for checkpoints and the bounded export queue:

* Workload: `/var/lib/luncur-retention/workloads/acme-prod`.
* Audit: `/var/lib/luncur-retention/audit`.

Do not share these storage directories between collectors. The configuration
starts tailing new data by default, bounds record size, uses a memory limiter,
batching, disk-backed queue and finite retries; tune them to the workload and
disk capacity. Monitor queue saturation, failed exports, disk use, backlog and
log rotations. Very large records, unwritten batches, exhausted queues, failed
disks, rotations and prolonged outages can cause loss; retries may duplicate
records. This is not an exactly-once delivery or tamper-proof audit guarantee.
Avoid emitting secrets in application stdout/stderr. Use backend access,
immutability and retention policies for compliance-grade archives.

## Archive immutable Release metadata

Stream a single namespace's immutable Release records into a bounded NDJSON
file, then send it to your existing SQL importer, search service, or object
storage client. Each record has the original cluster ID, namespace, name, UID,
creation time and validated Release spec. Use the tuple of cluster, namespace
and UID as a deduplication key. No arbitrary Kubernetes annotations, labels,
Secrets, or artifact contents are exported. The command uses the caller's
Kubernetes list RBAC and never writes or deletes resources.

```sh
# Do not upload a partial archive if pagination or output fails.
tmp=$(mktemp)
if luncur native-release export-all -n acme-prod --cluster-id=prod-a \
    --max-records=200 > "$tmp"; then
  # Replace with your authorized external archival client/unique path.
  aws s3 cp "$tmp" s3://example-archive/unique-release-export.ndjson
fi
rm -f "$tmp"
```

The limit defaults to 200, can be configured up to 10,000, and is a hard
failure rather than silent truncation. The list uses bounded pages and the
Kubernetes consistent continuation tokens; expired tokens or invalid records
abort the operation. Treat stdout as incomplete until exit code 0.
Select a larger limit if quota was increased, or use per-Release export.
Make sure the external archive was saved and verified before deleting old
Release objects. SBOM, build logs, artifacts, signatures and images themselves
continue to live in external registries or object storage and are referenced
by digest and checksum rather than downloaded through Luncur.

## Verification

Unit tests cover scope, metadata-only audit config, queue bounds, HTTPS-only
export endpoints, source separation and pagination failure. CI validates the
rendered collector configuration using an actual pinned-version OTel
Collector Contrib container with network disabled. This checks configuration
rather than delivery to a real backend. Configure and test real backend
credentials, audit coverage, retention, encryption and failure handling
independently. No external receiver is required for native Luncur to run.

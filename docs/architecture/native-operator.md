# Native operator (experimental)

The native operator is an **opt-in greenfield runtime**, not a migration or replacement for `luncur up` / `luncur serve`. It requires an existing Kubernetes cluster (including K3s) and has no Luncur SQLite, PostgreSQL, Redis, local data directory, registry or message broker requirement. The Kubernetes API persists application desired state and the most recent status only. Deployment, Service and HPA are native resources; Gateway API integration is optional. The default mode remains unchanged.

## Try on a disposable cluster

Build an image containing this commit (the sample tag is for a local kind cluster):

```sh
docker build -t luncur-native:dev .
kind load docker-image luncur-native:dev
kubectl apply -k deploy/native
kubectl -n luncur-native-system rollout status deploy/luncur-native
kubectl apply -f deploy/native/examples/application.yaml
kubectl -n luncur-apps get lapp -w
```

For external clusters, push that build to a reachable OCI registry and set the operator Deployment's image in a Kustomize overlay before applying. The manifests deliberately don't assume an existing Luncur release contains the experimental command.

The `Application` in the example runs an unprivileged web image with two replicas behind a private Service. In another terminal:

```sh
kubectl -n luncur-apps port-forward svc/native-hello 8080:8080
kubectl -n luncur-apps get deploy,svc,hpa
kubectl -n luncur-apps logs deploy/native-hello --follow
kubectl -n luncur-apps patch lapp hello --type=merge -p '{"spec":{"replicas":3}}'
kubectl -n luncur-apps delete svc native-hello
# The operator recreates the owned Service from the Application on watch events.
```

Change `spec.image` to a new **digest** (recommended) or tag to deploy a new image; change it back to roll back the desired image. This is ordinary Kubernetes rolling deployment rather than the legacy Luncur rollout engine. Do not use `kubectl rollout undo` for these Deployments: the controller will reconcile them to the declared spec again. `spec.kind: worker` omits the port and Service. Optional `scaling: {minReplicas: 2, maxReplicas: 10, targetCPU: 70}` enables a CPU HPA if metrics-server is present; the HPA owns the replica count instead of the operator. When changing scaling modes, confirm HPA convergence and capacity; the operator does not promise zero disruption for scaling transitions. `configMapRefs`, `secretRefs` and `imagePullSecrets` refer only to resources in the same namespace. Reference a new ConfigMap/Secret name or image revision to trigger a rollout if environment values change; updating an existing referenced object does not restart Pods automatically. Application images must support the restricted pod security profile (non-root, no extra Linux capabilities). Deleting an Application lets Kubernetes garbage collect its owned children, without touching unrelated resources or external data.

For Gateway API support, use `kubectl apply -k deploy/native-gateway` **instead** (requires a working Gateway API implementation, an existing Gateway with an appropriate listener and AllowedRoutes, DNS/TLS managed externally). Add an application route, e.g.:

```yaml
route:
  gatewayName: public
  gatewayNamespace: gateway-system
  hostnames: [hello.example.com]
```

The route config belongs under `spec`. The controller reports progress until the route reports Accepted and ResolvedRefs for the current generation. This is not external HTTP reachability or a certificate probe. Remove all application routes before disabling Gateway mode. Restrict allowed hostnames and namespace attachment on your gateway/admission configuration; only trusted users should create routes.

## State, availability and isolation

* Namespaced `Application` CRD: desired state, current observed generation, phase, current replica counts, a single bounded Ready condition. Native ReplicaSet retention is bounded to five old revisions. No append-only events, logs, file blobs or user tables in etcd.
* One controller per workload namespace, a separate operator namespace, two replicas with a coordination Lease, unique process identity, bounded workers, startup cache sync timeout and per-reconcile timeout. Shared watches filter managed workload objects and suppress status-only edits to the Application. Actual writes check owner UID and resource version; same-name unowned resources are never adopted or removed. Server-side apply doesn't force third-party field ownership. An unchanged desired hash plus live desired-field match skips unnecessary writes; deleted children and drift trigger reconcile or rate-limited retry. The work queue is only a derived cache: restarting reads the API again.
* The manifest runs restricted workloads with service-account token automount disabled; the operator has no Secret read or cluster-admin permission. Keep the system namespace separate from tenants. Application authors are trusted to deploy code and therefore to access Secret/ConfigMap references in their own workload namespace; use separate namespaces for distinct trust boundaries. Use Kubernetes RBAC, quotas and network/admission policies per namespace. Do not bind untrusted users to the operator role. Configure Kubernetes Secret encryption at rest and protect etcd snapshots.
* The install includes a **controller failover mechanism**, not a guarantee of highly available Kubernetes, Gateway, stateful apps or storage. Deploy on an HA Kubernetes cluster (e.g. K3s with three server nodes), with independent worker nodes and reachable external services to survive a node failure. Set a unique Lease name/role and separate RoleBinding for each additional watched namespace. No built-in proxy is running in the native mode: application traffic never passes through the controller.

## History and large data

| Data | Storage | Native core behavior |
| --- | --- | --- |
| Application desired state/current status | Kubernetes API | Built in |
| Current stdout/stderr | Kubernetes/container runtime | `kubectl logs` |
| Long-term logs | Existing log backend such as Loki or S3-compatible storage | Optional collector, not etcd |
| Security audit | API server audit policy + remote backend / archive | Optional cluster-admin setup |
| Large files/images/build artifacts | Object storage / OCI registry | Refer to external storage, no blobs in CRD |
| Searchable audit/reporting indexes | External SQL/search backend if required | Not mandatory; not implemented as a built-in query service |

Use [`deploy/native/observability/audit-policy.yaml`](https://github.com/sutantodadang/luncur/blob/main/deploy/native/observability/audit-policy.yaml) as an **example** of metadata-only audit policy for Luncur namespaces. Review/merge with existing cluster policy; do not overwrite broader audit obligations. Set kube-apiserver `--audit-policy-file` and `--audit-log-path=/var/log/kubernetes/audit/audit.log` (or configure its audit webhook). With K3s these are API-server args managed by the cluster administrator. No user passwords, secret data or request bodies are logged by this example. Native Kubernetes authentication and authorization supply the actor identity; this mode has no separate login database.

`fluent-bit-apps.conf` and `fluent-bit-audit.conf` in that directory are optional includes for an existing [Fluent Bit S3 output](https://docs.fluentbit.io/manual/data-pipeline/outputs/s3) collector. Set `LUNCUR_CLUSTER_ID` (unique per cluster), `LUNCUR_LOG_BUCKET`, `LUNCUR_AUDIT_BUCKET` and `AWS_REGION`; use your approved credential provider and encrypted buckets with separately limited IAM roles/prefixes. Adjust paths/namespace filters to match your installation. Application logs are scoped to the two sample namespaces. Include the audit config **only on control-plane machines**, with approved read-only access to the audited file, not on all nodes. A collector must own persistent writable `/var/lib/fluent-bit` per node and access only approved read-only log directories. Logs are compressed and uploaded in batches; positions and upload staging use bounded disk/memory buffering, not the Kubernetes API. These example files are not a Helm installation and require the collector and credentials to be configured by the administrator. Validate a test event in the bucket, storage permissions, retention and retry behavior before relying on the pipeline. Rotation, node disk loss, outages exceeding buffers and oversized records can cause loss; this is not an exactly-once/compliance guarantee. For compliance consider a managed durable audit webhook, immutable retention and verified delivery. Use S3 lifecycle policies for retention; use an index (Loki/search/SQL) only if needed.

## Deliberate scope of the first native runtime

This is not feature parity with the existing dashboard/CLI/server. The first usable slice is prebuilt-image web/worker applications, native rolling updates/scaling, optional routes, status and restart-safe reconciliation. `kubectl` is the authenticated client; no new open HTTP endpoint is exposed. The existing UI and API continue using the legacy path. Future slices need a declarative Release/Build pipeline, authenticated SSE dashboard using Kubernetes authorization, organization/approval policy, stateful add-ons, migrations and performance/failover measurements. Do not advertise this as an enterprise SLA or move existing production apps without a tested migration plan. Argo/GitOps tools can operate these CRDs via the Kubernetes API today.

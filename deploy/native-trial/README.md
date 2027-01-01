# Single-node native trial (not a stable release)

Try the same Kubernetes-native binary and manifests as the native CI suite,
without a Luncur SQLite/PostgreSQL control-plane database or external registry
for the control-plane image. This is a create-only disposable cluster
installation, not an upgrade or migration of an existing Luncur instance.

## Prerequisites

- A **fresh, disposable**, single-node Linux K3s cluster (amd64 or arm64) with
  a working local kubeconfig and sufficient space/CPU/RAM for Kubernetes and
  the workloads. Do not run on a production/shared cluster.
- A local shell with Bash, tar, sha256sum, kubectl and sufficient cluster
  permissions to create CRDs and namespaced resources. Network access to pull
  the example nginx workload image is needed.
- Transfer the two matching artifact files from the successful **Native trial**
  GitHub Actions run for the commit being tested. The CI artifact is Linux
  amd64. Only use trusted artifacts, after reviewing the commit and checking
  that its regular CI and docs checks are green. The checksum detects
  corruption; it is not an independent signature or provenance attestation.

Pushing a version or candidate tag (for example `v0.10.0-rc.1`) runs this
workflow for that commit as well. Use the run whose `COMMIT` matches the
reviewed candidate commit; the package is still an Actions artifact, not a
stable runtime switch or a GitHub Release.

Unzip the GitHub Actions artifact (if downloaded as a ZIP), then:

```sh
sha256sum -c luncur-native-trial-*.tar.gz.sha256
tar -xzf luncur-native-trial-*.tar.gz
cd bundle
sha256sum -c SHA256SUMS
cat COMMIT ARCH manifests/IMAGE
```

On the K3s node, import the image into its local containerd. Confirm this is
the **disposable** cluster and that the default context is the intended one.

```sh
sudo k3s kubectl get nodes
sudo k3s ctr images import image.tar
sudo bash install.sh --kubeconfig /etc/rancher/k3s/k3s.yaml --context default --confirm-disposable
```

The installer refuses existing native CRDs or known Luncur namespaces, an
unavailable API, and nodes of a different architecture. Kubernetes CRDs are
cluster-scoped even though workloads use separate trial namespaces. It does
not automatically install K3s, change any default runtime, delete resources,
or recover a partial install. On failure inspect the named trial resources;
re-create the disposable cluster to retry, rather than deleting arbitrary CRDs.

## View and test

On the VPS, leave this running:

```sh
sudo k3s kubectl -n luncur-trial-system port-forward --address 127.0.0.1 deployment/luncur-native-dashboard 8080:8080
```

On your computer (or phone SSH client with local port-forward support), open a
second terminal and forward the local port over SSH:

```sh
ssh -N -L 8080:127.0.0.1:8080 user@your-vps
```

Open **http://127.0.0.1:8080** on that same device. Do not bind the dashboard
to a public IP or expose it with an unauthenticated reverse proxy. This trial
uses the loopback-only read-only dashboard; team login/mutations require the
separately configured OIDC/TLS and RBAC overlays.

In a separate VPS shell change desired replicas and see the dashboard update
without a page refresh:

```sh
sudo k3s kubectl -n luncur-trial-apps patch application hello --type=merge -p '{"spec":{"replicas":2}}'
sudo k3s kubectl -n luncur-trial-apps get applications,deployments,pods
sudo k3s kubectl -n luncur-trial-apps logs deployment/native-hello
```

## Build from source instead

On a trusted Linux amd64/arm64 build machine with Docker, Git and the Go
version in go.mod, check out the reviewed commit and run:

```sh
bash deploy/native-trial/build.sh /tmp/luncur-trial
```

The builder takes the exact committed contents of HEAD (not local edits),
stamps the full source SHA into the image tag and version, and produces the
same artifact layout. Copy the resulting tar.gz and checksum to the VPS.
No Docker daemon or Go toolchain is required on the K3s node if using a
prebuilt package. Reference image manifests use Never so the control-plane
image cannot silently fall back to a registry.

## Existing legacy cluster (permanent migration preparation)

Do **not** run this create-only trial installer on your existing Luncur K3s
cluster. The bundle also includes the matching standalone Linux `luncur`
binary (covered by SHA256SUMS); run `./luncur version` to check its identity.
It can inventory, plan and stage migration against a reviewed existing cluster
without replacing the installed legacy binary. The separate
`prepare-migration.sh` script can prepare the **first** native tenant alongside
existing legacy workloads on the same single-node K3s cluster:

```sh
sudo k3s ctr images import image.tar
sudo bash prepare-migration.sh plan --kubeconfig /etc/rancher/k3s/k3s.yaml \
  --context default --source-namespace luncur-acme --target-namespace acme-native > plan.txt
# Review plan.txt and copy the exact planID value. Use the same arguments.
sudo bash prepare-migration.sh apply --kubeconfig /etc/rancher/k3s/k3s.yaml \
  --context default --source-namespace luncur-acme --target-namespace acme-native \
  --plan-id REVIEWED_PLAN_ID
```

Use the actual source namespace from the reviewed cluster. The script refuses
existing native CRDs, destination namespaces, missing legacy workloads,
wrong architecture and changed plan identity; a partial installation needs
manual inspection. It creates only native CRDs, two new namespaces and
tenant resources. It does not switch traffic, migrate data or stop legacy. The control-plane archive can
be imported on a single-node staging/legacy cluster after review; use a
digest-pinned registry image on multi-node installations. Follow the
[legacy-to-native migration guide](https://github.com/sutantodadang/luncur/blob/main/docs/architecture/native-migration.md#prepare-native-on-the-existing-cluster).
Keep legacy installed and retain verified backups until acceptance and rollback
testing passes. The package is still experimental, not a production release.

## Scope

Two operator and two dashboard Pods demonstrate the native process layout,
but **one node is not high availability**. This package tests a basic
Application and live monitoring, not production routing, builds, team
authentication, data recovery, multi-node failover, throughput/latency or
legacy migration. Configure and validate optional components using the native
operator guide before considering production.

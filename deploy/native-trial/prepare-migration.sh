#!/usr/bin/env bash
# First native tenant on a reviewed *existing* single-node legacy cluster.
# The standalone trial installer remains disposable-only.
set -euo pipefail
die() { echo "$*" >&2; exit 1; }
usage() {
  cat >&2 <<'USAGE'
Usage: bash prepare-migration.sh plan|apply --kubeconfig FILE --context NAME
  --source-namespace NAME --target-namespace NAME [--plan-id SHA]
  [--gateway --gateway-pod-namespace NAME --gateway-pod-label-key KEY
   --gateway-pod-label-value VALUE --gateway-backend-port PORTS]
Plan prints the exact proposed resources and fingerprint; apply requires the
same flags plus the reviewed plan ID. No legacy writes or traffic switching.
USAGE
  exit 2
}
[[ $# -ge 1 ]] || usage
mode=$1
shift
[[ $mode == plan || $mode == apply ]] || usage
kubeconfig="" context="" source="" target="" expected=""
gateway=()
while [[ $# -gt 0 ]]; do
  case $1 in
    --gateway) gateway+=("$1"); shift ;;
    --gateway-pod-namespace|--gateway-pod-label-key|--gateway-pod-label-value|--gateway-backend-port)
      [[ $# -ge 2 && $2 != --* ]] || usage
      gateway+=("$1=$2"); shift 2 ;;
    --kubeconfig|--context|--source-namespace|--target-namespace|--plan-id)
      [[ $# -ge 2 && $2 != --* ]] || usage
      case $1 in
        --kubeconfig) kubeconfig=$2 ;;
        --context) context=$2 ;;
        --source-namespace) source=$2 ;;
        --target-namespace) target=$2 ;;
        --plan-id) expected=$2 ;;
      esac
      shift 2 ;;
    *) usage ;;
  esac
done
[[ -f $kubeconfig && -n $context && -n $source && -n $target && $source != "$target" ]] || usage
[[ $source =~ ^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$ ]] || die "Invalid source namespace."
[[ $source != default && $source != kube-* && $source != luncur-system && $source != luncur-native-system ]] || die "Source must be a legacy workload namespace, not a system namespace."
if [[ $mode == apply ]]; then
  [[ $expected =~ ^[a-f0-9]{64}$ ]] || die "Reviewed --plan-id required."
else
  [[ -z $expected ]] || usage
fi
root=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
(cd "$root" && sha256sum --quiet -c SHA256SUMS)
sha=$(cat "$root/COMMIT")
arch=$(cat "$root/ARCH")
image=$(cat "$root/manifests/IMAGE")
[[ $sha =~ ^[a-f0-9]{40}$ && $image == "docker.io/library/luncur-native:trial-$sha" ]] || die "Bundle commit/image mismatch."
[[ $arch == amd64 || $arch == arm64 ]] || die "Unsupported bundle architecture."
[[ $("$root/luncur" version 2>&1) == "trial-$sha" ]] || die "Bundle CLI/version mismatch."
k=(kubectl --kubeconfig "$kubeconfig" --context "$context")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# The trusted CLI validates the new tenant name and complete Gateway config.
# Never pass arbitrary user flags or accept a user-edited manifest on apply.
"$root/luncur" native-tenant render "$target" --operator-image="$image" --local-image "${gateway[@]}" > "$tmp/tenant.yaml"
# The renderer's first object is the tenant namespace; later documents require
# the namespace to exist before real server-side dry-run can validate them.
awk '/^---$/{exit} {print}' "$tmp/tenant.yaml" > "$tmp/tenant-namespace.yaml"
awk 'seen{print} /^---$/{seen=1}' "$tmp/tenant.yaml" > "$tmp/tenant-resources.yaml"
[[ -s $tmp/tenant-namespace.yaml && -s $tmp/tenant-resources.yaml ]] || die "Incomplete rendered tenant."
cat > "$tmp/system.yaml" <<'YAML'
apiVersion: v1
kind: Namespace
metadata:
  name: luncur-native-system
  labels:
    pod-security.kubernetes.io/enforce: restricted
    pod-security.kubernetes.io/audit: restricted
    pod-security.kubernetes.io/warn: restricted
YAML
m=$root/manifests
# Bind the review to a real cluster and existing source, never a context name
# alone. This first-bootstrap path refuses any existing native CRDs or either
# destination namespace, including partial prior installations.
cluster=$("${k[@]}" get namespace kube-system -o jsonpath='{.metadata.uid}')
source_uid=$("${k[@]}" get namespace "$source" -o jsonpath='{.metadata.uid}')
source_deleting=$("${k[@]}" get namespace "$source" -o jsonpath='{.metadata.deletionTimestamp}')
[[ -n $cluster && -n $source_uid && -z $source_deleting ]] || die "Source or cluster identity unavailable."
workloads=$("${k[@]}" -n "$source" get deployments,cronjobs -l app.kubernetes.io/managed-by=luncur -o name | LC_ALL=C sort)
[[ -n $workloads ]] || die "No legacy-managed Deployment or CronJob found in source namespace."
for ns in luncur-native-system "$target"; do
  existing=$("${k[@]}" get namespace "$ns" --ignore-not-found -o name)
  [[ -z $existing ]] || die "Destination namespace $ns exists; inspect, do not overwrite."
done
crds=$("${k[@]}" get crd -o name)
if grep -Eq '\.luncur\.dev$' <<< "$crds"; then
  die "Native CRDs already exist; review the existing installation instead."
fi
if [[ ${#gateway[@]} -gt 0 ]]; then
  # This prepares an operator, not the Gateway, DNS or listeners.
  "${k[@]}" get crd httproutes.gateway.networking.k8s.io -o name >/dev/null
  "${k[@]}" wait --for=condition=Established --timeout=20s crd/httproutes.gateway.networking.k8s.io >&2
fi
nodes=$("${k[@]}" get nodes -o name)
[[ $nodes =~ ^node/[^[:space:]]+$ ]] || die "Local image preparation requires exactly one node."
platform=$("${k[@]}" get "$nodes" -o jsonpath='{.status.nodeInfo.operatingSystem}/{.status.nodeInfo.architecture}')
node_uid=$("${k[@]}" get "$nodes" -o jsonpath='{.metadata.uid}')
unschedulable=$("${k[@]}" get "$nodes" -o jsonpath='{.spec.unschedulable}')
[[ $platform == "linux/$arch" && -n $node_uid && $unschedulable != true ]] || die "Node must be schedulable and match bundle architecture."
"${k[@]}" wait --for=condition=Ready --timeout=30s "$nodes" >&2
{
  printf 'commit=%s\ncontext=%s\nclusterUID=%s\nsource=%s\nsourceUID=%s\ntarget=%s\nnodeUID=%s\nplatform=%s\n' "$sha" "$context" "$cluster" "$source" "$source_uid" "$target" "$node_uid" "$platform"
  printf '%s\n' "$workloads"
  for file in "$m/application-crd.yaml" "$m/release-crd.yaml" "$tmp/system.yaml" "$tmp/tenant.yaml"; do
    sha256sum "$file" | cut -d' ' -f1
  done
} > "$tmp/identity"
plan_id=$(sha256sum "$tmp/identity" | cut -d' ' -f1)
if [[ $mode == plan ]]; then
  cat "$tmp/identity"
  printf 'planID=%s\n---\n' "$plan_id"
  cat "$m/application-crd.yaml"; printf '\n---\n'
  cat "$m/release-crd.yaml"; printf '\n---\n'
  cat "$tmp/system.yaml"; printf '\n---\n'
  cat "$tmp/tenant.yaml"
  exit 0
fi
[[ $expected == "$plan_id" ]] || die "Plan changed; review a fresh plan."
# Dry-run the cluster-scoped objects before any write. Once fresh namespaces
# exist, validate all namespaced resources before any of those are created.
"${k[@]}" create --dry-run=server -f "$m/application-crd.yaml" -f "$m/release-crd.yaml" -f "$tmp/system.yaml" -f "$tmp/tenant-namespace.yaml" >/dev/null
"${k[@]}" create -f "$m/application-crd.yaml" -f "$m/release-crd.yaml"
"${k[@]}" wait --for=condition=Established --timeout=60s crd/applications.luncur.dev crd/releases.luncur.dev
"${k[@]}" create -f "$tmp/system.yaml" -f "$tmp/tenant-namespace.yaml"
# The quota controller adopts newly established CRD resource types async.
# Wait for that discovery before creating the real budget, otherwise its
# initial status omits count/applications.luncur.dev and admission rejects
# the first Application. The probe budget is empty and removed immediately.
quota_ready=0
for attempt in {1..40}; do
  probe="luncur-quota-discovery-$attempt"
  "${k[@]}" -n "$target" create resourcequota "$probe" --hard=count/applications.luncur.dev=25,count/releases.luncur.dev=200 >/dev/null 2>&1 || continue
  for _ in {1..5}; do
    used=$("${k[@]}" -n "$target" get resourcequota "$probe" -o jsonpath='{.status.used}' 2>/dev/null || true)
    if [[ $used == *applications.luncur.dev* && $used == *releases.luncur.dev* ]]; then quota_ready=1; break; fi
    sleep 1
  done
  "${k[@]}" -n "$target" delete resourcequota "$probe" --ignore-not-found >/dev/null 2>&1 || true
  [[ $quota_ready == 1 ]] && break
  sleep 1
done
[[ $quota_ready == 1 ]] || die "Quota controller did not discover native resource types; retry after inspecting the prepared namespace."
"${k[@]}" create --dry-run=server -f "$tmp/tenant-resources.yaml" >/dev/null
"${k[@]}" create -f "$tmp/tenant-resources.yaml"
"${k[@]}" -n luncur-native-system rollout status "deployment/lnt-$target" --timeout=180s
echo "Native tenant $target prepared. Legacy $source was not modified. Review quota, connectivity and migration plans before activation."

#!/usr/bin/env bash
# Create-only install for a disposable, single-node cluster. No upgrades,
# teardown, registry pushes, legacy migration, or public dashboard exposure.
set -euo pipefail
usage() {
  echo "Usage: $0 --kubeconfig FILE --context NAME --confirm-disposable" >&2
  exit 2
}
[[ $# == 5 && $1 == --kubeconfig && $3 == --context && $5 == --confirm-disposable ]] || usage
[[ -f $2 && -n $4 ]] || usage
k=(kubectl --kubeconfig "$2" --context "$4")
root=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
(cd "$root" && sha256sum --quiet -c SHA256SUMS)
arch=$(cat "$root/ARCH")
sha=$(cat "$root/COMMIT")
[[ $arch == amd64 || $arch == arm64 ]] || { echo "Invalid bundle architecture" >&2; exit 1; }
[[ $sha =~ ^[0-9a-f]{40}$ ]] || { echo "Invalid bundle commit" >&2; exit 1; }
[[ $(cat "$root/manifests/IMAGE") == "docker.io/library/luncur-native:trial-$sha" ]] || exit 1
# Refuse even partially installed native trials. Shared CRDs are cluster-wide.
for name in luncur-trial-system luncur-trial-apps luncur-native-system luncur-apps luncur-system luncur; do
  existing=$("${k[@]}" get namespace "$name" --ignore-not-found -o name)
  if [[ -n $existing ]]; then
    echo "Namespace $name already exists; use a fresh disposable cluster." >&2
    exit 1
  fi
done
crds=$("${k[@]}" get crd -o name)
if grep -Eq '\.luncur\.dev$' <<< "$crds"; then
  echo "Luncur CRDs already exist; refusing to change shared APIs." >&2
  exit 1
fi
nodes=$("${k[@]}" get nodes -o name)
[[ $nodes =~ ^node/[^[:space:]]+$ ]] || { echo "Expected exactly one node" >&2; exit 1; }
node_platform=$("${k[@]}" get "$nodes" -o jsonpath='{.status.nodeInfo.operatingSystem}/{.status.nodeInfo.architecture}')
[[ $node_platform == "linux/$arch" ]] || {
  echo "Node architecture does not match bundle: linux/$arch" >&2; exit 1;
}
unschedulable=$("${k[@]}" get "$nodes" -o jsonpath='{.spec.unschedulable}')
[[ $unschedulable != true ]] || {
  echo "Node is unschedulable" >&2; exit 1;
}
"${k[@]}" wait --for=condition=Ready --timeout=60s "$nodes"
m=$root/manifests
"${k[@]}" create -f "$m/application-crd.yaml" -f "$m/release-crd.yaml"
"${k[@]}" wait --for=condition=Established --timeout=60s crd/applications.luncur.dev crd/releases.luncur.dev
"${k[@]}" create -f "$m/operator.yaml"
"${k[@]}" create -f "$m/dashboard.yaml"
"${k[@]}" -n luncur-trial-system rollout status deployment/luncur-native --timeout=180s
"${k[@]}" -n luncur-trial-system rollout status deployment/luncur-native-dashboard --timeout=180s
"${k[@]}" create -f "$m/hello.yaml"
"${k[@]}" -n luncur-trial-apps wait --for=condition=Ready --timeout=180s application/hello
printf '\nNative trial %s ready. Dashboard: use loopback kubectl port-forward and SSH tunnel (README.md).\n' "$sha"

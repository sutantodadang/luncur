#!/usr/bin/env bash
# Render the trial from the same reviewed manifests used by native CI.
set -euo pipefail
if [[ $# != 2 || ! $1 =~ ^[0-9a-f]{40}$ ]]; then
  echo "Usage: $0 <full commit SHA> <output directory>" >&2
  exit 2
fi
sha=$1
out=$2
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
image="docker.io/library/luncur-native:trial-$sha"
mkdir -p "$out"
render() {
  sed -e 's/luncur-native-system/luncur-trial-system/g' \
      -e 's/luncur-apps/luncur-trial-apps/g' \
      -e "s|image: luncur-native:dev|image: $image|g" \
      -e 's/imagePullPolicy: IfNotPresent/imagePullPolicy: Never/g' "$1"
}
render "$root/deploy/native/operator.yaml" > "$out/operator.yaml"
render "$root/deploy/native-dashboard/base/dashboard.yaml" > "$out/dashboard.yaml"
sed -e 's/luncur-apps/luncur-trial-apps/g' -e 's/replicas: 2/replicas: 1/' \
  "$root/deploy/native/examples/application.yaml" > "$out/hello.yaml"
cp "$root/deploy/native/application-crd.yaml" "$root/deploy/native/release-crd.yaml" "$out/"
printf '%s\n' "$image" > "$out/IMAGE"

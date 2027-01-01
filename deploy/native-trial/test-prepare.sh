#!/usr/bin/env bash
set -euo pipefail
src=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
bundle=$tmp/bundle
mkdir -p "$bundle/manifests" "$tmp/bin"
sha=0123456789012345678901234567890123456789
cp "$src/prepare-migration.sh" "$bundle/"
printf '%s\n' "$sha" > "$bundle/COMMIT"
printf 'amd64\n' > "$bundle/ARCH"
printf 'docker.io/library/luncur-native:trial-%s\n' "$sha" > "$bundle/manifests/IMAGE"
touch "$tmp/config" "$bundle/manifests/application-crd.yaml" "$bundle/manifests/release-crd.yaml"
cat > "$bundle/luncur" <<'CLI'
#!/usr/bin/env bash
set -euo pipefail
if [[ $1 == version ]]; then echo trial-0123456789012345678901234567890123456789; exit; fi
[[ $1 == native-tenant && $2 == render && $3 == native-test && $5 == --local-image ]] || exit 9
cat <<'YAML'
apiVersion: v1
kind: Namespace
metadata:
  name: native-test
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: native-test
  namespace: native-test
YAML
CLI
chmod +x "$bundle/luncur"
(cd "$bundle" && sha256sum ARCH COMMIT luncur prepare-migration.sh manifests/* > SHA256SUMS)
cat > "$tmp/bin/kubectl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ $1 == --kubeconfig && $3 == --context && $4 == migration ]] || exit 90
shift 4
case "$*" in
  'get namespace kube-system -o jsonpath={.metadata.uid}') echo cluster-uid ;;
  'get namespace legacy-test -o jsonpath={.metadata.uid}')
    [[ $MODE != api-error ]] || exit 1
    if [[ $MODE == changed-source ]]; then echo changed; else echo source-uid; fi ;;
  'get namespace legacy-test -o jsonpath={.metadata.deletionTimestamp}') ;;
  '-n legacy-test get deployments,cronjobs '*)
    if [[ $MODE != empty-source ]]; then echo deployment.apps/old-web; fi ;;
  'get namespace '*)
    if [[ $MODE == namespace ]]; then echo namespace/native-test; fi ;;
  'get crd -o name')
    if [[ $MODE == crd ]]; then echo customresourcedefinition.apiextensions.k8s.io/applications.luncur.dev; fi ;;
  'get nodes -o name')
    echo node/test
    if [[ $MODE == multinode ]]; then echo node/second; fi ;;
  'get node/test -o jsonpath={.status.nodeInfo.operatingSystem}/{.status.nodeInfo.architecture}')
    if [[ $MODE == arch ]]; then echo linux/arm64; else echo linux/amd64; fi ;;
  'get node/test -o jsonpath={.metadata.uid}') echo node-uid ;;
  'get node/test -o jsonpath={.spec.unschedulable}') ;;
  'wait '*|'-n luncur-native-system rollout status '*) ;;
  '-n native-test get resourcequota luncur-quota-discovery-'*) echo '{"count/applications.luncur.dev":"0","count/releases.luncur.dev":"0"}' ;;
  '-n native-test create resourcequota luncur-quota-discovery-'*|'-n native-test delete resourcequota '*) ;;
  'create '*) echo "$*" >> "$MUTATIONS" ;;
  *) echo "Unexpected invocation $*" >&2; exit 90 ;;
esac
MOCK
chmod +x "$tmp/bin/kubectl"
export PATH="$tmp/bin:$PATH" MUTATIONS="$tmp/mutations"
args=(--kubeconfig "$tmp/config" --context migration --source-namespace legacy-test --target-namespace native-test)
: > "$MUTATIONS"
MODE=ok bash "$bundle/prepare-migration.sh" plan "${args[@]}" > "$tmp/plan"
plan_id=$(sed -n 's/^planID=//p' "$tmp/plan")
[[ $plan_id =~ ^[a-f0-9]{64}$ && ! -s $MUTATIONS ]]
for mode in api-error changed-source empty-source namespace crd multinode arch; do
  if MODE=$mode bash "$bundle/prepare-migration.sh" apply "${args[@]}" --plan-id "$plan_id"; then
    echo "Unsafe migration preparation accepted: $mode" >&2; exit 1
  fi
  [[ ! -s $MUTATIONS ]]
done
if MODE=ok bash "$bundle/prepare-migration.sh" apply "${args[@]}" --plan-id "$(printf '%064d' 0)"; then
  echo "Mismatched fingerprint accepted" >&2; exit 1
fi
[[ ! -s $MUTATIONS ]]
MODE=ok bash "$bundle/prepare-migration.sh" apply "${args[@]}" --plan-id "$plan_id"
[[ $(wc -l < "$MUTATIONS") == 5 ]]
echo "Permanent native preparation preflight contracts passed"

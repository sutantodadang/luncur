#!/usr/bin/env bash
# Fail-closed preflight contracts; actual cluster smoke is in Native trial CI.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin" "$tmp/bundle"
bundle=$tmp/bundle
sha=0123456789012345678901234567890123456789
bash "$root/render.sh" "$sha" "$bundle/manifests"
cp "$root/install.sh" "$bundle/"
cp "$root/README.md" "$bundle/"
printf 'amd64\n' > "$bundle/ARCH"
printf '%s\n' "$sha" > "$bundle/COMMIT"
touch "$bundle/image.tar" "$tmp/kubeconfig"
(cd "$bundle" && sha256sum ARCH COMMIT image.tar install.sh README.md manifests/* > SHA256SUMS)
cat > "$tmp/bin/kubectl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ $1 == --kubeconfig && $3 == --context && $4 == trial ]] || exit 90
shift 4
case "$*" in
  'get namespace '*)
    [[ $MODE != api-error ]] || exit 1
    if [[ $MODE == namespace && $3 == luncur-trial-system ]]; then echo namespace/luncur-trial-system; fi
    ;;
  'get crd -o name')
    if [[ $MODE == crd ]]; then echo customresourcedefinition.apiextensions.k8s.io/applications.luncur.dev; fi
    ;;
  'get nodes -o name')
    echo node/single
    if [[ $MODE == multinode ]]; then echo node/second; fi
    ;;
  'get node/single -o jsonpath={.status.nodeInfo.operatingSystem}/{.status.nodeInfo.architecture}')
    if [[ $MODE == arch ]]; then echo linux/arm64; else echo linux/amd64; fi
    ;;
  'get node/single -o jsonpath={.spec.unschedulable}')
    [[ $MODE != node-error ]] || exit 1
    if [[ $MODE == unschedulable ]]; then echo true; fi
    ;;
  'create '*)
    echo "$*" >> "$MUTATIONS"
    ;;
  'wait '*|'-n luncur-trial-system rollout status '*|'-n luncur-trial-apps wait '*) ;;
  *) echo "unexpected invocation: $*" >&2; exit 90 ;;
esac
MOCK
chmod +x "$tmp/bin/kubectl"
export PATH="$tmp/bin:$PATH" MUTATIONS="$tmp/mutations"
for mode in api-error namespace crd multinode arch node-error unschedulable; do
  : > "$MUTATIONS"
  if MODE=$mode bash "$bundle/install.sh" --kubeconfig "$tmp/kubeconfig" --context trial --confirm-disposable; then
    echo "Preflight unexpectedly passed: $mode" >&2; exit 1
  fi
  [[ ! -s $MUTATIONS ]] || { echo "Mutated cluster on $mode" >&2; exit 1; }
done
: > "$MUTATIONS"
echo tampered >> "$bundle/manifests/dashboard.yaml"
if MODE=ok bash "$bundle/install.sh" --kubeconfig "$tmp/kubeconfig" --context trial --confirm-disposable; then
  echo "Corrupt package accepted" >&2; exit 1
fi
[[ ! -s $MUTATIONS ]]
bash "$root/render.sh" "$sha" "$bundle/manifests"
MODE=ok bash "$bundle/install.sh" --kubeconfig "$tmp/kubeconfig" --context trial --confirm-disposable
[[ $(wc -l < "$MUTATIONS") == 4 ]]
echo "Native trial preflight contracts passed"

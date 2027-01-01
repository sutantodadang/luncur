#!/usr/bin/env bash
# Build a portable offline control-plane image archive from exactly HEAD.
# Needs Linux, Go (go.mod version), Docker, git, tar and sha256sum.
set -euo pipefail
if [[ $# != 1 ]]; then
  echo "Usage: $0 <output directory>" >&2
  exit 2
fi
[[ $(uname -s) == Linux ]] || { echo "Build on Linux" >&2; exit 2; }
case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) echo "Unsupported build architecture" >&2; exit 2 ;;
esac
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
mkdir -p "$1"
out=$(cd "$1" && pwd)
sha=$(git -C "$root" rev-parse HEAD)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/src" "$tmp/image" "$tmp/bundle/manifests"
# Ignore local edits, including untracked Go sources; all output is from HEAD.
git -C "$root" archive "$sha" | tar -xf - -C "$tmp/src"
src=$tmp/src
bundle=$tmp/bundle
version="trial-$sha"
image="docker.io/library/luncur-native:$version"
(
  cd "$src"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -buildvcs=false \
    -ldflags="-s -w -X github.com/sutantodadang/luncur/internal/cli.version=$version" \
    -o "$tmp/image/luncur" ./cmd/luncur
)
docker build --platform "linux/$arch" -t "$image" \
  -f "$src/e2e/fixtures/native-operator/Dockerfile" "$tmp/image"
[[ $(docker image inspect "$image" --format '{{.Os}}/{{.Architecture}}') == "linux/$arch" ]] || {
  echo "Built image does not match Linux/$arch" >&2; exit 1;
}
docker save -o "$bundle/image.tar" "$image"
cp "$tmp/image/luncur" "$bundle/luncur"
bash "$src/deploy/native-trial/render.sh" "$sha" "$bundle/manifests"
cp "$src/deploy/native-trial/install.sh" "$bundle/install.sh"
cp "$src/deploy/native-trial/prepare-migration.sh" "$bundle/prepare-migration.sh"
cp "$src/deploy/native-trial/README.md" "$bundle/README.md"
printf '%s\n' "$sha" > "$bundle/COMMIT"
printf '%s\n' "$arch" > "$bundle/ARCH"
(
  cd "$bundle"
  sha256sum ARCH COMMIT image.tar luncur install.sh prepare-migration.sh README.md manifests/* > SHA256SUMS
)
name="luncur-native-trial-linux-$arch-$sha.tar.gz"
tar -czf "$out/$name" -C "$tmp" bundle
(cd "$out" && sha256sum "$name" > "$name.sha256")
printf 'Trial archive: %s/%s\n' "$out" "$name"

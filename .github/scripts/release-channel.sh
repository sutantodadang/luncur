#!/usr/bin/env bash
# Resolve only explicit version tags. Anything outside our supported release
# version format fails closed instead of moving the stable latest pointers.
set -euo pipefail
version=${1:-}
number='(0|[1-9][0-9]*)'
core="v${number}[.]${number}[.]${number}"
if [[ "$version" =~ ^${core}$ ]]; then
  printf 'stable\n'
elif [[ "$version" =~ ^${core}-(alpha|beta|rc)[.]${number}$ ]]; then
  printf 'prerelease\n'
else
  echo "Unsupported release tag; use vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-(alpha|beta|rc).N" >&2
  exit 1
fi

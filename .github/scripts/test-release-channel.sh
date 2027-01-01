#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
for tag in v0.0.0 v1.2.3 v123.45.67; do
  [[ "$(bash release-channel.sh "$tag")" == stable ]]
done
for tag in v0.4.0-rc.1 v2.0.0-beta.0 v10.0.0-alpha.12; do
  [[ "$(bash release-channel.sh "$tag")" == prerelease ]]
done
for tag in '' v1 v1.0 v01.0.0 v1.0.0-rc v1.0.0-rc.01 v1.0.0-preview v1.0.0+build latest 'v1.0.0;echo bad'; do
  if bash release-channel.sh "$tag" >/dev/null 2>&1; then
    echo "Unexpectedly accepted $tag" >&2
    exit 1
  fi
done

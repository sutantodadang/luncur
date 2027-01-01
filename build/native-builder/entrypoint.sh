#!/bin/sh
set -eu
set -o pipefail
umask 077

# The Job provides these values; no shell fragments or credentials are accepted
# from a Build spec. The remote daemon must be isolated per trust domain.
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0
mkdir -p "$HOME" "$TMPDIR" /work/repo /work/source
git init -q /work/repo
git -C /work/repo -c http.followRedirects=false -c protocol.allow=never -c protocol.https.allow=always fetch --no-tags --depth=1 "$LUNCUR_GIT_URL" "$LUNCUR_GIT_COMMIT"
test "$(git -C /work/repo rev-parse FETCH_HEAD)" = "$LUNCUR_GIT_COMMIT"
# Git archive excludes .git, credentials, and untracked files; no submodule
# or LFS download is performed.
git -C /work/repo archive "$LUNCUR_GIT_COMMIT" | tar -x -C /work/source
context="$(realpath "/work/source/$LUNCUR_BUILD_CONTEXT")"
case "$context" in
    /work/source|/work/source/*) ;;
    *) echo "build context escapes repository" >&2; exit 1 ;;
esac
test -f "$context/Dockerfile"
test ! -L "$context/Dockerfile"

# No insecure registry flag, local daemon socket, or arbitrary build args.
buildctl --addr "$LUNCUR_BUILDKIT_ADDR" \
    --tlscacert /buildkit-tls/ca.pem --tlscert /buildkit-tls/cert.pem --tlskey /buildkit-tls/key.pem \
    build --frontend dockerfile.v0 --local "context=$context" --local "dockerfile=$context" \
    --output "type=image,name=$LUNCUR_IMAGE_REF,push=true" \
    --metadata-file /work/metadata.json --progress plain
digest="$(jq -er '.["containerimage.digest"] | select(type == "string" and test("^sha256:[a-f0-9]{64}$"))' /work/metadata.json)"
printf '%s\n' "$digest" > /dev/termination-log

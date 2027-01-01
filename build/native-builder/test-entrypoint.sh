#!/bin/bash
# No external Git, BuildKit, registry, or credentials required. Exercise the
# exact production runner with temporary mount paths and stubbed transports.
set -euo pipefail
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin" "$root/tree"
printf 'FROM scratch\n' > "$root/tree/Dockerfile"
tar -cf "$root/source.tar" -C "$root/tree" .
export FIXTURE_ROOT="$root"
export LUNCUR_GIT_URL=https://github.com/example/demo
export LUNCUR_GIT_COMMIT=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
export LUNCUR_BUILDKIT_ADDR=tcp://builder.invalid:1234
export LUNCUR_IMAGE_REF=registry.example.invalid/team/demo:build-abc
export LUNCUR_BUILD_CONTEXT=.
export HOME="$root/work/home" TMPDIR="$root/work/tmp"

cat > "$root/bin/git" <<'MOCK'
#!/bin/bash
set -euo pipefail
case " $* " in
  *" init "*) ;;
  *" fetch "*)
    [[ " $* " == *" http.followRedirects=false "* ]]
    [[ " $* " == *" protocol.allow=never "* ]]
    [[ " $* " == *" protocol.https.allow=always "* ]]
    [[ "${@: -1}" == "$LUNCUR_GIT_COMMIT" ]]
    if [[ "${LUNCUR_PRIVATE_GIT_URL:-}" != "" ]]; then
      [[ " $* " == *" credential.useHttpPath=true "* ]]
      [[ " $* " == *" credential.helper=$FIXTURE_ROOT/git-credential.sh "* ]]
      credential="$(printf 'protocol=https\nhost=github.com\npath=example/demo\n\n' | bash "$FIXTURE_ROOT/git-credential.sh" get)"
      [[ "$credential" == $'username=fixture-user\npassword=fixture-token' ]]
    fi
    ;;
  *" rev-parse "*) echo "${FIXTURE_COMMIT:-$LUNCUR_GIT_COMMIT}" ;;
  *" archive "*) cat "$FIXTURE_ROOT/source.tar" ;;
  *) exit 1 ;;
esac
MOCK
cat > "$root/bin/buildctl" <<'MOCK'
#!/bin/bash
set -euo pipefail
[[ " $* " == *" --addr $LUNCUR_BUILDKIT_ADDR "* ]]
[[ " $* " == *" --tlscacert $FIXTURE_ROOT/tls/ca.pem "* ]]
[[ " $* " == *" --tlscert $FIXTURE_ROOT/tls/cert.pem "* ]]
[[ " $* " == *" --tlskey $FIXTURE_ROOT/tls/key.pem "* ]]
[[ " $* " == *" --output type=image,name=$LUNCUR_IMAGE_REF,push=true "* ]]
[[ " $* " != *insecure* ]]
[[ " $* " == *" --local context=$FIXTURE_ROOT/work/source "* ]]
test -f "$FIXTURE_ROOT/work/source/Dockerfile"
printf '{"containerimage.digest":"%s"}\n' "${FIXTURE_DIGEST:-sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}" > "$FIXTURE_ROOT/work/metadata.json"
exit "${FIXTURE_EXIT:-0}"
MOCK
chmod +x "$root/bin/"*
export PATH="$root/bin:$PATH"
# Mount paths are the only substitutions; no changes to execution logic.
sed -e "s|/work|$root/work|g" -e "s|/buildkit-tls|$root/tls|g" -e "s|/git-auth|$root/git-auth|g" -e "s|/usr/local/bin/luncur-native-git-credential|$root/git-credential.sh|g" -e "s|/dev/termination-log|$root/result|g" "$(dirname "$0")/entrypoint.sh" > "$root/entrypoint.sh"
bash "$root/entrypoint.sh"
test "$(cat "$root/result")" = sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
for failure in digest commit build; do
  rm -f "$root/result"
  case "$failure" in
    digest) export FIXTURE_DIGEST=invalid ;;
    commit) export FIXTURE_COMMIT=wrong ;;
    build) export FIXTURE_EXIT=1 ;;
  esac
  if bash "$root/entrypoint.sh"; then
    echo "unexpected success: $failure" >&2; exit 1
  fi
  test ! -e "$root/result"
  unset FIXTURE_DIGEST FIXTURE_COMMIT FIXTURE_EXIT
done
# Private fetch only receives the read-only Git credential files. Git helper
# refuses other hosts, paths and protocols; store/erase never write.
mkdir -p "$root/git-auth"
printf '%s' fixture-user > "$root/git-auth/username"
printf '%s' fixture-token > "$root/git-auth/token"
sed "s|/git-auth|$root/git-auth|g" "$(dirname "$0")/git-credential.sh" > "$root/git-credential.sh"
export LUNCUR_PRIVATE_GIT_URL="$LUNCUR_GIT_URL"
rm -f "$root/result"
bash "$root/entrypoint.sh" fetch-only
test ! -e "$root/result"
test ! -e "$root/work/repo"
test -f "$root/work/source/Dockerfile"
for bad_request in \
  'protocol=http\nhost=github.com\npath=example/demo\n\n' \
  'protocol=https\nhost=attacker.invalid\npath=example/demo\n\n' \
  'protocol=https\nhost=github.com\npath=other/demo\n\n'; do
  if printf '%b' "$bad_request" | bash "$root/git-credential.sh" get > "$root/credential-output"; then
    echo "wrong credential target accepted" >&2; exit 1
  fi
  test ! -s "$root/credential-output"
done
printf 'protocol=https\nhost=github.com\npath=example/demo\n\n' | bash "$root/git-credential.sh" store > "$root/credential-output"
test ! -s "$root/credential-output"
# Simulate the build container without the Git Secret mount.
mv "$root/git-auth" "$root/unmounted"
unset LUNCUR_PRIVATE_GIT_URL
bash "$root/entrypoint.sh" build-only
test "$(cat "$root/result")" = sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
echo "native build runner contract passed"

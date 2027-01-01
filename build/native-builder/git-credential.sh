#!/bin/sh
# Git credential helper restricted to the one admin-configured repository.
# Only Git receives stdout from the "get" operation. Never store credentials.
set -eu
[ "${1:-}" = get ] || exit 0
case "${LUNCUR_PRIVATE_GIT_URL:-}" in
    https://*/*) ;;
    *) exit 1 ;;
esac
approved="${LUNCUR_PRIVATE_GIT_URL#https://}"
approved_host="${approved%%/*}"
approved_path="${approved#*/}"
protocol= host= path=
while IFS= read -r line && [ -n "$line" ]; do
    case "$line" in
        protocol=*) protocol="${line#protocol=}" ;;
        host=*) host="${line#host=}" ;;
        path=*) path="${line#path=}" ;;
    esac
done
[ "$protocol" = https ] && [ "$host" = "$approved_host" ] && [ "$path" = "$approved_path" ] || exit 1
username="$(cat /git-auth/username)"
token="$(cat /git-auth/token)"
# Disallow control/whitespace characters so credentials cannot introduce
# additional credential protocol fields. Never echo either on errors.
case "$username" in ''|*[[:space:][:cntrl:]]*) exit 1 ;; esac
case "$token" in ''|*[[:space:][:cntrl:]]*) exit 1 ;; esac
printf 'username=%s\npassword=%s\n\n' "$username" "$token"

# Only the client is copied. No daemon, container runtime or rootless
# namespace setup runs in a Luncur Build Job.
FROM moby/buildkit:rootless AS buildkit
FROM alpine:3.23
RUN apk add --no-cache git ca-certificates jq
COPY --from=buildkit /usr/bin/buildctl /usr/local/bin/buildctl
COPY --chmod=0555 entrypoint.sh /usr/local/bin/luncur-native-builder
COPY --chmod=0555 git-credential.sh /usr/local/bin/luncur-native-git-credential
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/luncur-native-builder"]

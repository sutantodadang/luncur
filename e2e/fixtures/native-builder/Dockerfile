# Deterministic Job fixture: exercises real Kubernetes admission, pod
# termination state, owner refs and result handling, not a remote BuildKit.
FROM busybox:1.37
USER 65532:65532
ENTRYPOINT ["sh", "-c", "case \"$LUNCUR_IMAGE_REF\" in */fail:*) exit 1;; */bad:*) echo invalid >/dev/termination-log;; *) echo sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa >/dev/termination-log;; esac"]

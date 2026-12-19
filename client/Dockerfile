# The client's container image (ADR 0045), for unattended work such as
# "flarefs backup run" (docs/operating.md). GoReleaser builds it from the
# release's own binaries (.goreleaser.yaml, dockers_v2), so it compiles
# nothing. Renovate updates the base's digest, and each update releases.
#
# Mounting from it isn't supported: the base has no FUSE tools.
FROM cgr.dev/chainguard/static:latest@sha256:9616212efb30553fb3426d2ce6dc82ff0c0199b209052683a76401331b654b80
ARG TARGETPLATFORM
ENTRYPOINT [ "/usr/bin/flarefs" ]
COPY $TARGETPLATFORM/flarefs /usr/bin/
USER 65532

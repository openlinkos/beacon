# The Beacon image (beacon, and beacon-probe).
#
# The binaries are compiled outside the image and placed at <platform>/beacon and <platform>/beacon-probe
# in the build context (GoReleaser does this when releasing). beacon-probe is the probe agent, which a probe
# location runs from the same image (--entrypoint beacon-probe IMAGE agent, with BEACON_PROBE_GATEWAY and
# BEACON_PROBE_TOKEN). The workspace is already embedded
# in beacon, so the image needs no Node runtime or separate web server. This file only copies files, and the
# final stage has no RUN, so building the arm64 image needs no QEMU. The base images are pinned by digest and
# updated by Dependabot.

# The data directories belong to nonroot (65532): a new named volume takes this ownership.
FROM --platform=$BUILDPLATFORM docker.io/library/busybox:1.38@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5 AS files
RUN mkdir -p /out/var/lib/beacon /out/var/lib/beacon-probe /out/etc/beacon/catalog /out/etc/beacon/monitors \
 && chown 65532:65532 /out/var/lib/beacon /out/var/lib/beacon-probe \
 && chmod 0700 /out/var/lib/beacon /out/var/lib/beacon-probe

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
ARG TARGETPLATFORM
COPY --from=files /out/ /
COPY --chmod=0755 $TARGETPLATFORM/beacon /usr/local/bin/beacon
COPY --chmod=0755 $TARGETPLATFORM/beacon-probe /usr/local/bin/beacon-probe
USER 65532:65532
EXPOSE 17001 17002 17006
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/usr/local/bin/beacon", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/beacon"]
CMD ["serve"]

#!/bin/sh
# Measures beacon-probe as a machine's collector, in a Linux container: resident memory and CPU at a
# collection interval of 5 and of 15 seconds with every collector plugin and every kind of security
# event on, and the series a machine writes. It needs Docker and Go.
#   sh scripts/collector-measure.sh [-measure 2m] [-warm 30s]
# The container shares the Docker host's process and network namespaces and has the three capabilities of
# deploy/probe/beacon-probe-machine.service, so that the collector sees a whole machine's processes and
# may use the kernel's proc connector, as it does when installed.
set -eu
measure=2m
warm=30s
while [ $# -gt 0 ]; do
  case "$1" in
    -measure) measure=$2; shift 2 ;;
    -warm) warm=$2; shift 2 ;;
    *) echo "usage: collector-measure.sh [-measure 2m] [-warm 30s]" >&2; exit 2 ;;
  esac
done
root=$(cd "$(dirname "$0")/.." && pwd)
arch=$(docker version -f '{{.Server.Arch}}')
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' -o "$out/beacon-probe" ./cmd/beacon-probe &&
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -o "$out/collectorbench" ./internal/testutil/collectorbench)
ls -l "$out/beacon-probe" | awk '{ printf "binary                   %.1f MB (linux/'"$arch"', stripped)\n", $5 / 1048576 }'
for interval in 5 15; do
  docker run --rm --pid=host --network=host --cap-drop=ALL \
    --cap-add=DAC_READ_SEARCH --cap-add=SYS_PTRACE --cap-add=NET_ADMIN \
    -v "$out:/bench:ro" debian:stable-slim \
    /bench/collectorbench -probe /bench/beacon-probe -interval "$interval" -warm "$warm" -measure "$measure"
done

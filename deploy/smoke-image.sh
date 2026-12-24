#!/usr/bin/env bash
# Builds this checkout as the image compose.yaml names, so that the installation tests run the branch and not a
# published release, and leaves the binaries beside it (linux/amd64).
#   bash deploy/smoke-image.sh BUILD_DIRECTORY
set -euo pipefail

build=${1:?the directory for the binaries}
root=$(cd "$(dirname "$0")/.." && pwd)
image=$(sed -n 's/^ *image: \(ghcr\.io\/openlinkos\/beacon\):.*/\1/p' "$root/deploy/compose.yaml")
version=$(sed -n 's/.*BEACON_VERSION:-\(v[^}]*\)}.*/\1/p' "$root/deploy/compose.yaml")
test -n "$image" && test -n "$version"
# The script that installs a probe without Docker downloads the same release.
test "$version" = "$(sed -n 's/^version=\([^ ]*\).*/\1/p' "$root/deploy/probe/install.sh")"
commit=$(git -C "$root" rev-parse HEAD)

mkdir -p "$build"
build=$(cd "$build" && pwd)
(cd "$root" && sh scripts/build-workspace.sh >/dev/null)
for command in beacon beacon-probe beacon-oncall; do
  (cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$build/linux/amd64/$command" \
    -ldflags "-s -w -X github.com/openlinkos/beacon/internal/version.Version=${version#v} -X github.com/openlinkos/beacon/internal/version.Commit=$commit" \
    "./cmd/$command")
done
docker build -q --platform linux/amd64 -t "$image:$version" -f "$root/Dockerfile" "$build" >/dev/null
printf 'Built %s:%s from this checkout (%s).\n' "$image" "$version" "$commit"

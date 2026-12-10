#!/bin/sh
# Build the browser extension with the console's toolchain: type-check it, then bundle it into
# contrib/browser-extension/dist/chrome and dist/firefox (unpacked) and a zip of each, and test what
# was built. A release passes its version, which the manifests carry.
set -eu

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
pnpm --dir frontend install --frozen-lockfile
frontend/node_modules/.bin/tsc -p contrib/browser-extension --noEmit
node contrib/browser-extension/build.mjs "${1:-}"
node --test contrib/browser-extension/test/*.test.mjs

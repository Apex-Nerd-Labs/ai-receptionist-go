#!/usr/bin/env bash
# Build one native release binary with GoReleaser and stage it for packaging.
#
# Usage: scripts/release-build.sh [GOOS GOARCH]
#   Set RELEASE_BUILD_SNAPSHOT=1 to force a snapshot build even when tags exist.
#   Defaults to the host platform. Output: prebuilt/<goos>_<goarch>/aireceptionist
#
# The release workflow runs this once per platform on a native runner, uploads
# prebuilt/, and the publish job collects every prebuilt/ directory before
# running "goreleaser release". See .goreleaser.yaml.
set -euo pipefail

cd "$(dirname "$0")/.."

goos="${1:-$(go env GOOS)}"
goarch="${2:-$(go env GOARCH)}"

if [ "$(go env GOOS)" != "$goos" ] || [ "$(go env GOARCH)" != "$goarch" ]; then
  echo "release-build: refusing to cross-compile ${goos}/${goarch} on $(go env GOOS)/$(go env GOARCH); cgo builds must be native" >&2
  exit 1
fi

export RELEASE_CGO_ENABLED=1
rm -rf dist
snapshot=()
if [ "${RELEASE_BUILD_SNAPSHOT:-}" = "1" ] || ! git describe --tags --abbrev=0 >/dev/null 2>&1; then
  snapshot=(--snapshot) # requested by CI, or no tags yet
fi
# Bash 3.2 with set -u treats an empty array as unset, so expand snapshot only
# when there are elements.
# GitHub Actions installs the prebuilt GoReleaser binary with goreleaser-action
# and sets GORELEASER_PREINSTALLED=1. Locally, run GoReleaser through go run.
if [ "${GORELEASER_PREINSTALLED:-}" = "1" ]; then
  command -v goreleaser >/dev/null 2>&1 || { echo "release-build: goreleaser not found on PATH" >&2; exit 1; }
  CGO_ENABLED=1 TARGET="${goos}_${goarch}" goreleaser build --clean --single-target --skip=pre-hooks,post-hooks ${snapshot[@]+"${snapshot[@]}"}
else
  CGO_ENABLED=1 TARGET="${goos}_${goarch}" go run github.com/goreleaser/goreleaser/v2@v2.20.7 build --clean --single-target --skip=pre-hooks,post-hooks ${snapshot[@]+"${snapshot[@]}"}
fi

bin="$(find dist -type f -name aireceptionist -path "*${goos}_${goarch}*" | head -n 1)"
if [ -z "$bin" ]; then
  echo "release-build: no binary found in dist/ for ${goos}/${goarch}" >&2
  exit 1
fi
mkdir -p "prebuilt/${goos}_${goarch}"
cp "$bin" "prebuilt/${goos}_${goarch}/aireceptionist"
chmod +x "prebuilt/${goos}_${goarch}/aireceptionist"
echo "release-build: staged prebuilt/${goos}_${goarch}/aireceptionist"

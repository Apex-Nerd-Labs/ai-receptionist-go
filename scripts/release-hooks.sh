#!/usr/bin/env bash
# GoReleaser build hooks that substitute natively built binaries.
#
#   release-hooks.sh pre  GOOS GOARCH [TARGETS]
#   release-hooks.sh post BINARY GOOS GOARCH [TARGETS]
#
# TARGETS is GORELEASER_TARGETS: empty for a full release (every target needs a
# native binary in prebuilt/GOOS_GOARCH/), or a comma-separated list such as
# "darwin/arm64" for a host-only snapshot (other targets are left as built).
set -euo pipefail

cd "$(dirname "$0")/.."

wanted() {
  local goos="$1" goarch="$2" targets="$3"
  [ -z "$targets" ] && return 0
  case ",$targets," in
    *",$goos/$goarch,"*) return 0 ;;
  esac
  return 1
}

stage="${1:-}"
case "$stage" in
  pre)
    goos="$2"; goarch="$3"; targets="${GORELEASER_TARGETS:-}"
    if ! wanted "$goos" "$goarch" "$targets"; then
      echo "release-hooks: ${goos}/${goarch} is not in GORELEASER_TARGETS=${targets}; skipping"
      exit 0
    fi
    src="prebuilt/${goos}_${goarch}/aireceptionist"
    if [ ! -f "$src" ]; then
      echo "release-hooks: missing native binary $src (run scripts/release-build.sh $goos $goarch)" >&2
      exit 1
    fi
    mkdir -p .prebuilt-ok
    touch ".prebuilt-ok/${goos}_${goarch}"
    echo "release-hooks: using native $src for ${goos}/${goarch}"
    ;;
  post)
    bin="$2"; goos="$3"; goarch="$4"; targets="${GORELEASER_TARGETS:-}"
    if ! wanted "$goos" "$goarch" "$targets"; then
      exit 0
    fi
    src="prebuilt/${goos}_${goarch}/aireceptionist"
    if [ ! -f ".prebuilt-ok/${goos}_${goarch}" ] || [ ! -f "$src" ]; then
      echo "release-hooks: no native binary was staged for ${goos}/${goarch}" >&2
      exit 1
    fi
    cp "$src" "$bin"
    chmod +x "$bin"
    echo "release-hooks: packaged native $src as $bin"
    ;;
  *)
    echo "usage: $0 pre|post ..." >&2
    exit 2
    ;;
esac

#!/usr/bin/env bash
set -euo pipefail

# Cross-compiles the production binary for the six supported targets
# (linux, windows, darwin; amd64, arm64) with the flags of scripts/build.sh
# (CGO_ENABLED=0, -tags embedui, -trimpath), using the frontend already built
# into internal/webui/dist, and checks each binary's build information with
# go version -m: cgo disabled, the embedui tag, and no module dependency, so
# that nothing but the standard library is linked in. A successful build
# proves that the target compiles, not that the binary runs there. Windows
# binaries get their icon and version information (scripts/windows-resources.sh).
#
# Usage: scripts/cross-build.sh [--help]
# Environment:
#   VERSION  version to stamp (default: git describe, or "dev" outside Git)
#   OUT_DIR  output directory (default: bin/cross); binaries are named
#            modbusly-<os>-<arch>, with .exe for Windows
# Exit codes: 0 success, 1 missing tool or frontend, invalid VERSION, failed
# build or check, 2 usage error.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly REPO_ROOT
readonly TARGETS=(linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64)

usage() {
  sed -n '4,19p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

fail() {
  echo "error: $*" >&2
  exit 1
}

# check_binary FILE fails unless FILE was built without cgo, with the embedui
# tag and from the standard library alone.
check_binary() {
  local info
  info="$(go version -m "$1")" || fail "$1: no Go build information"
  grep -qxF $'\tbuild\tCGO_ENABLED=0' <<<"$info" || fail "$1: not built with CGO_ENABLED=0"
  grep -qE $'^\tbuild\t-tags=(.*,)?embedui(,.*)?$' <<<"$info" || fail "$1: not built with -tags embedui"
  if grep -q $'^\tdep\t' <<<"$info"; then
    fail "$1: links module dependencies: $(grep $'^\tdep\t' <<<"$info" | cut -f3 | tr '\n' ' ')"
  fi
}

main() {
  case "${1:-}" in
    "") ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      echo "error: unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac

  command -v go >/dev/null 2>&1 || fail "go is required; see docs/development.md"
  [[ -f "$REPO_ROOT/internal/webui/dist/index.html" ]] ||
    fail "internal/webui/dist is missing; build the frontend first (npm run build in web/)"

  local version="${VERSION:-}"
  if [[ -z "$version" ]]; then
    version="$(git -C "$REPO_ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)"
  fi
  # As in scripts/build.sh: the version becomes part of -ldflags.
  if [[ ! "$version" =~ ^[0-9A-Za-z][0-9A-Za-z._+-]*$ ]]; then
    fail "invalid VERSION '$version'; use letters, digits and . _ + -"
  fi

  local out_dir="${OUT_DIR:-$REPO_ROOT/bin/cross}"
  mkdir -p "$out_dir"

  # Icon and version information of the Windows binaries.
  VERSION="$version" "$REPO_ROOT/scripts/windows-resources.sh"

  local target goos goarch output
  for target in "${TARGETS[@]}"; do
    goos="${target%/*}"
    goarch="${target#*/}"
    output="$out_dir/modbusly-$goos-$goarch"
    if [[ "$goos" == "windows" ]]; then
      output+=".exe"
    fi
    echo "==> $goos/$goarch: $output"
    (cd "$REPO_ROOT" && CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -tags embedui -trimpath \
      -ldflags "-s -w -X main.version=$version" -o "$output" ./cmd/modbusly)
    check_binary "$output"
  done
  echo "==> Built and checked ${#TARGETS[@]} targets (version $version) in $out_dir"
}

main "$@"

#!/usr/bin/env bash
set -euo pipefail

# Builds the production binary: installs the locked frontend dependencies
# (npm ci), builds the frontend into internal/webui/dist and compiles a static
# Go binary (CGO_ENABLED=0) that embeds it (build tag embedui); for Windows
# with icon and version information (scripts/windows-resources.sh).
#
# Usage: scripts/build.sh [--help]
# Environment:
#   VERSION  version to stamp (default: git describe, or "dev" outside Git)
#   OUTPUT   output path (default: bin/modbusly, with .exe for GOOS=windows)
#   GOOS, GOARCH  target platform (default: this machine)
# Exit codes: 0 success, 1 missing tool, invalid VERSION or failed step, 2 usage error.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly REPO_ROOT

usage() {
  sed -n '4,14p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

require() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "error: $1 is required but not installed; see docs/development.md" >&2
    exit 1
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

  require go
  require npm

  local version="${VERSION:-}"
  if [[ -z "$version" ]]; then
    version="$(git -C "$REPO_ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)"
  fi
  # The version becomes part of -ldflags, so restrict it to characters that
  # cannot split or inject linker flags.
  if [[ ! "$version" =~ ^[0-9A-Za-z][0-9A-Za-z._+-]*$ ]]; then
    echo "error: invalid VERSION '$version'; use letters, digits and . _ + -" >&2
    exit 1
  fi

  local output="${OUTPUT:-}"
  if [[ -z "$output" ]]; then
    output="$REPO_ROOT/bin/modbusly"
    if [[ "$(go env GOOS)" == "windows" ]]; then
      output+=".exe"
    fi
  fi

  echo "==> Installing frontend dependencies (npm ci)"
  (cd "$REPO_ROOT/web" && npm ci --no-audit --no-fund)

  echo "==> Building frontend into internal/webui/dist"
  (cd "$REPO_ROOT/web" && npm run build)

  if [[ "$(go env GOOS)" == "windows" ]]; then
    VERSION="$version" "$REPO_ROOT/scripts/windows-resources.sh"
  fi

  echo "==> Building $output ($(go env GOOS)/$(go env GOARCH), version $version)"
  (cd "$REPO_ROOT" && CGO_ENABLED=0 go build -tags embedui -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "$output" ./cmd/modbusly)

  echo "==> Done: $output"
}

main "$@"

#!/usr/bin/env bash
set -euo pipefail

# Generates the Windows resources of modbusly.exe: the application icon
# (winres/icon-*.png, drawn from winres/icon.svg) and the version information
# shown in Explorer (winres/winres.json). It writes
# cmd/modbusly/rsrc_windows_amd64.syso and rsrc_windows_arm64.syso, which
# go build links into Windows binaries only, also with CGO_ENABLED=0. The
# files are generated, not committed (.gitignore). The tool, go-winres, is
# run with go run at a fixed version (Go checksum database); it never enters
# go.mod or a binary. Two runs with the same VERSION write identical files.
#
# Usage: scripts/windows-resources.sh [--clean] [--help]
#   --clean  remove the generated files instead
# Environment:
#   VERSION  version to stamp (default: git describe, or "dev" outside Git)
# Exit codes: 0 success, 1 missing tool, invalid VERSION or failed step, 2 usage error.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly REPO_ROOT
readonly GO_WINRES="github.com/tc-hib/go-winres@v0.3.3"
readonly OUT_PREFIX="$REPO_ROOT/cmd/modbusly/rsrc"

usage() {
  sed -n '4,17p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

fail() {
  echo "error: $*" >&2
  exit 1
}

main() {
  case "${1:-}" in
    "") ;;
    --clean)
      rm -f "$OUT_PREFIX"_windows_*.syso
      exit 0
      ;;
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

  local version="${VERSION:-}"
  if [[ -z "$version" ]]; then
    version="$(git -C "$REPO_ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)"
  fi
  version="${version#v}"
  # As in scripts/build.sh: only characters that cannot split arguments.
  if [[ ! "$version" =~ ^[0-9A-Za-z][0-9A-Za-z._+-]*$ ]]; then
    fail "invalid VERSION '$version'; use letters, digits and . _ + -"
  fi

  # The numeric version Windows shows as "File version" takes MAJOR.MINOR.PATCH
  # of a SemVer version; anything else (a snapshot, a commit) becomes 0.0.0.
  # The full version stays in the "Product version" text.
  local numeric="0.0.0"
  if [[ "$version" =~ ^([0-9]+\.[0-9]+\.[0-9]+) ]]; then
    numeric="${BASH_REMATCH[1]}"
  fi

  echo "==> Windows resources for version $version (file version $numeric.0)"
  (cd "$REPO_ROOT" && go run "$GO_WINRES" make \
    --in winres/winres.json \
    --arch amd64,arm64 \
    --out "$OUT_PREFIX" \
    --file-version "$numeric.0" \
    --product-version "$version")
}

main "$@"

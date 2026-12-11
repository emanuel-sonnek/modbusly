#!/usr/bin/env bash
set -euo pipefail

# Writes THIRD_PARTY_NOTICES.md: the licenses of the third-party software
# compiled into the Modbusly executable, which require their notices in
# copies of it. That is the Go standard library and runtime of the toolchain
# that builds the binary (go env GOROOT) and the npm packages bundled into
# the web interface, listed by the frontend build in
# internal/webui/dist/third-party-licenses.md. Run it after npm run build and
# with the Go toolchain of the release build.
#
# Usage: scripts/third-party-notices.sh [--help] OUTPUT
# Exit codes: 0 success, 1 missing tool or frontend build, 2 usage error.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly REPO_ROOT
readonly WEB_LICENSES="$REPO_ROOT/internal/webui/dist/third-party-licenses.md"

usage() {
  sed -n '4,13p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

fail() {
  echo "error: $*" >&2
  exit 1
}

main() {
  case "${1:-}" in
    -h | --help)
      usage
      exit 0
      ;;
    "" | -*)
      echo "error: expected the output path" >&2
      usage >&2
      exit 2
      ;;
  esac
  if [[ $# -ne 1 ]]; then
    echo "error: expected exactly one argument" >&2
    usage >&2
    exit 2
  fi
  local output="$1"

  command -v go >/dev/null 2>&1 || fail "go is required; see docs/development.md"
  [[ -f "$WEB_LICENSES" ]] ||
    fail "$WEB_LICENSES is missing; build the frontend first (npm run build in web/)"

  # In the repository, so that go selects the toolchain of go.mod, as the
  # build does.
  local goroot goversion
  goroot="$(cd "$REPO_ROOT" && go env GOROOT)"
  goversion="$(cd "$REPO_ROOT" && go env GOVERSION)"
  [[ -f "$goroot/LICENSE" ]] || fail "$goroot/LICENSE is missing"

  mkdir -p "$(dirname "$output")"
  {
    cat <<EOF
# Third-party notices

Modbusly is licensed under the MIT License (see LICENSE). Its executable also contains the third-party software below, whose licenses require these notices in every copy.

## Go standard library and runtime ($goversion)

Compiled into the executable. Source: https://go.dev

EOF
    cat "$goroot/LICENSE"
    cat <<'EOF'

## Web interface

The npm packages bundled into the web interface, which is embedded in the executable. Modbusly also serves this list at /third-party-licenses.md. A package listed without text declares its license in its package.json but ships no license file.
EOF
    echo
    # Drop the file's own title and introduction and nest its sections
    # under this heading.
    sed -e '1,/^## /{/^## /!d;}' -e 's/^## /### /' "$WEB_LICENSES"
  } >"$output"
  echo "==> Wrote $output"
}

main "$@"

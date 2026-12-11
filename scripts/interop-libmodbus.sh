#!/usr/bin/env bash
set -euo pipefail

# Runs the libmodbus interoperability tests (docs/testing.md): builds and
# starts the libmodbus test server with Podman, published on a free loopback
# port, waits until its health check answers a real Modbus request, runs the
# Go tests with the build tag interop_libmodbus against it and removes the
# server again, also when the tests fail. Server logs are printed on failure.
#
# Usage: scripts/interop-libmodbus.sh [--keep] [go test flags...]
#   --keep   leave the server running afterwards (remove it with
#            podman rm -f modbusly-interop-libmodbus)
#   Further arguments go to go test, for example -v or -run 'readBits'.
# Needs: Podman 4.9 or later, Go (go.mod).
# Exit codes: 0 tests pass; 1 missing tool or server not ready; otherwise
# the exit status of the failing podman or go test command.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly REPO_ROOT
readonly NAME="modbusly-interop-libmodbus"
readonly PORT=1502
readonly READY_TIMEOUT=120
# shellcheck source=scripts/test-server.sh
source "$REPO_ROOT/scripts/test-server.sh"

KEEP=0

usage() {
  sed -n '4,17p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

require() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "error: $1 is required but not installed; see docs/testing.md" >&2
    exit 1
  fi
}

cleanup() {
  local status=$?
  if ((status != 0)); then
    echo "==> libmodbus server logs" >&2
    server_logs "$NAME"
  fi
  if ((KEEP)); then
    echo "==> Server left running (--keep)"
  else
    server_remove "$NAME"
  fi
  exit "$status"
}

main() {
  local go_args=()
  while (($#)); do
    case "$1" in
      --keep) KEEP=1 ;;
      -h | --help)
        usage
        exit 0
        ;;
      *) go_args+=("$1") ;;
    esac
    shift
  done

  require go
  require podman

  trap cleanup EXIT

  echo "==> Building and starting the libmodbus test server"
  server_start "$NAME" libmodbus "$PORT" 64m 16
  server_wait "$NAME" "$READY_TIMEOUT"

  local address version
  address="$(server_address "$NAME" "$PORT")"
  version="$(podman exec "$NAME" /usr/local/bin/libmodbus-server --version)"
  echo "==> libmodbus $version ready on $address"

  echo "==> Running the interoperability tests"
  (cd "$REPO_ROOT" && MODBUSLY_INTEROP_LIBMODBUS_ADDR="$address" \
    go test -tags interop_libmodbus -count=1 "${go_args[@]}" ./internal/interop/)
}

main "$@"

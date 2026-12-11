# shellcheck shell=bash
# Shared helpers of scripts/interop-pymodbus.sh, scripts/interop-libmodbus.sh
# and scripts/e2e.sh: build, start, wait for, inspect and remove one Modbus
# test server container with Podman (docs/testing.md). Sourced, not run.
#
# A server is built from internal/interop/<suite>/Containerfile with
# --format docker (the OCI format drops the HEALTHCHECK), started read-only,
# without capabilities, with no-new-privileges and memory and process
# limits, and published on a free port of 127.0.0.1 only. Readiness is the
# image's health check, a real Modbus request; it is run with
# `podman healthcheck run`, because Podman's own schedule needs systemd.
#
# Functions (NAME is the container and image name):
#   server_start NAME SUITE PORT MEMORY PIDS
#   server_wait NAME TIMEOUT_SECONDS
#   server_address NAME PORT   prints 127.0.0.1:<published port>
#   server_logs NAME           prints the container log to standard error
#   server_remove NAME

# server_start NAME SUITE PORT MEMORY PIDS builds the image of SUITE and
# starts it as container NAME, replacing an old container of that name.
server_start() {
  local name="$1" suite="$2" port="$3" memory="$4" pids="$5"
  local root dir
  root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
  dir="$root/internal/interop/$suite"
  "$root/scripts/podman-pull.sh" --containerfile "$dir/Containerfile"
  podman build --format docker --quiet --tag "$name" "$dir" >/dev/null
  podman run --detach --replace --name "$name" \
    --read-only --cap-drop ALL --security-opt no-new-privileges:true \
    --memory "$memory" --pids-limit "$pids" --stop-timeout 5 \
    --publish "127.0.0.1::$port" \
    "$name" >/dev/null
}

# server_wait NAME TIMEOUT_SECONDS runs the health check once a second until
# it passes; it fails when the container exits or the time is up.
server_wait() {
  local name="$1" timeout="$2"
  for ((i = 0; i < timeout; i++)); do
    if podman healthcheck run "$name" >/dev/null 2>&1; then
      return 0
    fi
    if [[ "$(podman inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" != "true" ]]; then
      echo "error: $name exited during startup" >&2
      return 1
    fi
    sleep 1
  done
  echo "error: $name not healthy after ${timeout}s" >&2
  return 1
}

# server_address NAME PORT prints the loopback address PORT is published on.
server_address() {
  local address
  address="$(podman port "$1" "$2/tcp" | head -1)"
  if [[ ! "$address" =~ ^127\.0\.0\.1:[0-9]+$ ]]; then
    echo "error: unexpected published address '$address'" >&2
    return 1
  fi
  echo "$address"
}

server_logs() {
  podman logs "$1" >&2 2>&1 || true
}

# server_remove NAME removes the container; --ignore, because podman rm
# fails on a missing name.
server_remove() {
  podman rm --force --ignore --time 0 "$1" >/dev/null 2>&1 || true
}

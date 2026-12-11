#!/usr/bin/env bash
set -euo pipefail

# Smoke test of the production container image with Podman (docs/podman.md).
# Builds the image, checks its configuration and contents, starts it next to
# the PyModbus test server on an internal Podman network and runs the Go test
# cmd/modbusly/podman_test.go against the published port: web interface,
# session, reads and a write over the container network, and reads from a
# second PyModbus server published on the host's address that
# host.containers.internal resolves to and on the host's LAN address.
# Then checks the runtime user, shutdown, the data volume, access to the
# web interface over the LAN address, and refused configurations. Every
# container, network and volume it creates is removed at the end.
#
# Usage: scripts/podman-smoke.sh [--no-build]
#   --no-build  test the existing image instead of building it
# Needs: Podman 4.9 or later (rootless or root), Go (go.mod), curl.
# Environment:
#   MODBUSLY_IMAGE          image to build and test (default modbusly:smoke)
#   MODBUSLY_SMOKE_PORT     published port; this and the next port must be
#                           free (default 17702)
#   MODBUSLY_SMOKE_LAN_IP   LAN IPv4 address of this host (default: the source
#                           address of the default route; "none" skips the
#                           LAN checks)
# Exit codes: 0 all checks pass, 1 a check failed or a tool is missing,
# 2 usage error.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly REPO_ROOT
readonly PREFIX="modbusly-smoke"
readonly IMAGE="${MODBUSLY_IMAGE:-modbusly:smoke}"
readonly PYMODBUS_IMAGE="$PREFIX-pymodbus"
readonly PORT="${MODBUSLY_SMOKE_PORT:-17702}"
readonly VERSION="v0.0.0-smoke"
readonly READY_TIMEOUT=90

BUILD=1
TMP_DIR=""

usage() {
  sed -n '4,25p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

fail() {
  echo "error: $*" >&2
  exit 1
}

require() {
  command -v "$1" >/dev/null 2>&1 || fail "$1 is required but not installed; see docs/podman.md"
}

cleanup() {
  local status=$?
  if ((status != 0)); then
    for c in "$PREFIX" "$PREFIX-lan"; do
      if podman container inspect "$c" >/dev/null 2>&1; then
        echo "==> Logs of $c" >&2
        podman logs "$c" 2>&1 | sed "s/$MODBUSLY_TOKEN/<token>/g" >&2 || true
      fi
    done
  fi
  # --ignore: unlike docker rm -f, podman rm -f fails on a missing name.
  podman rm --force --ignore --time 0 "$PREFIX" "$PREFIX-lan" "$PREFIX-pymodbus" "$PREFIX-pymodbus-host" \
    "$PREFIX-inspect" >/dev/null 2>&1 || true
  for n in "$PREFIX-net" "$PREFIX-isolated"; do
    podman network rm --force "$n" >/dev/null 2>&1 || true
  done
  podman volume rm --force "$PREFIX-data" >/dev/null 2>&1 || true
  if [[ -n "$TMP_DIR" ]]; then
    rm -rf "$TMP_DIR"
  fi
  exit "$status"
}

# wait_healthy CONTAINER runs the image's health check until it passes.
# Podman schedules health checks with systemd timers, which do not exist on
# every host (containers, WSL without systemd), so the script runs the check
# itself instead of waiting for the reported status.
wait_healthy() {
  for ((i = 0; i < READY_TIMEOUT; i++)); do
    if podman healthcheck run "$1" >/dev/null 2>&1; then
      return 0
    fi
    if [[ "$(podman inspect -f '{{.State.Running}}' "$1")" != "true" ]]; then
      fail "$1 exited during startup"
    fi
    sleep 1
  done
  fail "$1 not healthy after ${READY_TIMEOUT}s"
}

# http_code URL prints the HTTP status of GET URL, or 000 without an answer.
# The URL is passed on standard input, so a token in it stays out of the
# process list.
http_code() {
  printf 'url = "%s"\n' "$1" | curl --config - --silent --output /dev/null \
    --max-time 5 --write-out '%{http_code}' || true
}

# expect_eq WHAT GOT WANT
expect_eq() {
  [[ "$2" == "$3" ]] || fail "$1 is '$2', want '$3'"
  echo "    ok: $1 = $3"
}

# expect_refused WANT_TEXT PODMAN_RUN_ARGS... checks that the image refuses
# a configuration with a usage error naming WANT_TEXT.
expect_refused() {
  local want="$1" out code
  shift
  set +e
  out="$(podman run --rm "$@" 2>&1)"
  code=$?
  set -e
  [[ "$code" == 2 && "$out" == *"$want"* ]] ||
    fail "podman run $* exited $code with '$out'; want exit 2 naming '$want'"
  echo "    ok: refused ($want)"
}

detect_lan_ip() {
  local ip="${MODBUSLY_SMOKE_LAN_IP:-}"
  if [[ -z "$ip" ]] && command -v ip >/dev/null 2>&1; then
    ip="$(ip -4 route get 1.1.1.1 2>/dev/null |
      awk '{for (i = 1; i < NF; i++) if ($i == "src") { print $(i + 1); exit }}')"
  fi
  if [[ "$ip" == "none" || ! "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    ip=""
  fi
  echo "$ip"
}

# host_gateway_ip prints the address host.containers.internal resolves to
# in a container, if it is an address of this machine (not under
# podman machine, where it belongs to the VM).
host_gateway_ip() {
  local ip
  ip="$(podman run --rm --entrypoint python \
    "$PYMODBUS_IMAGE" -c 'import socket; print(socket.gethostbyname("host.containers.internal"))')"
  if command -v ip >/dev/null 2>&1 && ip -o -4 addr show | grep -qw "inet $ip"; then
    echo "$ip"
  fi
}

check_image() {
  echo "==> Checking the image configuration"
  expect_eq "user" "$(podman image inspect -f '{{.Config.User}}' "$IMAGE")" "65532:65532"
  expect_eq "exposed ports" "$(podman image inspect -f '{{range $p, $_ := .Config.ExposedPorts}}{{$p}} {{end}}' "$IMAGE")" "7502/tcp "
  expect_eq "entrypoint" "$(podman image inspect -f '{{json .Config.Entrypoint}}' "$IMAGE")" '["/modbusly"]'
  expect_eq "command" "$(podman image inspect -f '{{json .Config.Cmd}}' "$IMAGE")" '["--allow-remote"]'
  expect_eq "health check" "$(podman image inspect -f '{{json .Config.Healthcheck.Test}}' "$IMAGE")" '["CMD","/modbusly","healthcheck"]'
  local env
  env="$(podman image inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$IMAGE")"
  grep -qx 'MODBUSLY_LISTEN=0.0.0.0:7502' <<<"$env" || fail "MODBUSLY_LISTEN is not 0.0.0.0:7502"
  grep -qx 'MODBUSLY_CONFIG_DIR=/data' <<<"$env" || fail "MODBUSLY_CONFIG_DIR is not /data"
  echo "    ok: environment sets MODBUSLY_LISTEN and MODBUSLY_CONFIG_DIR"

  echo "==> Checking the image contents"
  podman create --name "$PREFIX-inspect" "$IMAGE" >/dev/null
  podman export "$PREFIX-inspect" | tar -tf - >"$TMP_DIR/files"
  local forbidden
  forbidden="$(grep -E '(^|/)(node|nodejs|npm|npx|python[0-9.]*|perl|sh|bash|dash|ash|busybox|apt|apt-get|dpkg|curl|wget)$|libmodbus|node_modules|site-packages' "$TMP_DIR/files" || true)"
  [[ -z "$forbidden" ]] || fail "the image contains $(tr '\n' ' ' <<<"$forbidden")"
  grep -qx 'modbusly' "$TMP_DIR/files" || fail "/modbusly is missing"
  grep -qx 'data/' "$TMP_DIR/files" || fail "/data is missing"
  echo "    ok: $(wc -l <"$TMP_DIR/files") entries; no shell, Node.js, Python, libmodbus or package manager"
  podman cp "$PREFIX-inspect:/modbusly" "$TMP_DIR/modbusly"
  local info
  info="$(go version -m "$TMP_DIR/modbusly")"
  for want in 'CGO_ENABLED=0' '-tags=embedui' '-trimpath=true'; do
    grep -q -- "build[[:space:]]*$want" <<<"$info" || fail "the binary was not built with $want"
  done
  echo "    ok: static binary built with CGO_ENABLED=0, -tags=embedui, -trimpath"
  local version_out
  version_out="$(podman run --rm "$IMAGE" version)"
  [[ "$version_out" == *"web interface: embedded"* ]] || fail "version output '$version_out' lacks the embedded web interface"
  echo "    ok: $(head -1 <<<"$version_out"), web interface embedded"
}

check_refused_configurations() {
  echo "==> Checking refused configurations"
  # Replacing the command drops --allow-remote, so the image's 0.0.0.0
  # listener is refused instead of silently served.
  expect_refused "needs --allow-remote" "$IMAGE" --config-dir /data
  expect_refused "invalid --listen address" -e MODBUSLY_LISTEN=0.0.0.0 "$IMAGE"
  expect_refused "at least 32 characters" -e MODBUSLY_TOKEN=short "$IMAGE"
  expect_refused "MODBUSLY_ALLOWED_HOSTS" -e "MODBUSLY_ALLOWED_HOSTS=bad host" "$IMAGE"
}

# run_modbusly NAME PUBLISH [podman run options...] starts the image the way
# docs/podman.md recommends, listening on the port of PUBLISH (host:port).
# It runs on a user-defined network, as with Compose: from the default
# bridge, a host firewall may drop connections to ports published on the
# host's addresses (docs/podman.md).
run_modbusly() {
  local name="$1" publish="$2"
  shift 2
  podman run --detach --name "$name" --network "$PREFIX-net" \
    --read-only --cap-drop ALL --security-opt no-new-privileges:true \
    --memory 256m --pids-limit 128 \
    --env MODBUSLY_TOKEN --env "MODBUSLY_LISTEN=0.0.0.0:${publish##*:}" \
    --publish "$publish:${publish##*:}" \
    "$@" "$IMAGE" >/dev/null
}

check_lan_ui() {
  local lan_ip="$1" lan_port=$((PORT + 1))
  echo "==> Checking web interface access over the LAN address $lan_ip"
  run_modbusly "$PREFIX-lan" "$lan_ip:$lan_port"
  wait_healthy "$PREFIX-lan"
  expect_eq "LAN request without MODBUSLY_ALLOWED_HOSTS" "$(http_code "http://$lan_ip:$lan_port/")" "421"
  podman rm -f "$PREFIX-lan" >/dev/null
  run_modbusly "$PREFIX-lan" "$lan_ip:$lan_port" --env "MODBUSLY_ALLOWED_HOSTS=$lan_ip:$lan_port"
  wait_healthy "$PREFIX-lan"
  expect_eq "LAN request with MODBUSLY_ALLOWED_HOSTS" "$(http_code "http://$lan_ip:$lan_port/")" "200"
  expect_eq "LAN API request without a session" "$(http_code "http://$lan_ip:$lan_port/api/v1/status")" "401"
  expect_eq "LAN login with the launch token" "$(http_code "http://$lan_ip:$lan_port/session?token=$MODBUSLY_TOKEN")" "303"
  podman rm -f "$PREFIX-lan" >/dev/null
}

main() {
  case "${1:-}" in
    "") ;;
    --no-build) BUILD=0 ;;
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
  if [[ ! "$PORT" =~ ^[0-9]+$ ]] || ((PORT < 1024 || PORT > 65534)); then
    fail "MODBUSLY_SMOKE_PORT must be a number from 1024 to 65534"
  fi
  require podman
  require go
  require curl

  MODBUSLY_TOKEN="$(od -An -tx1 -N32 /dev/urandom | tr -d ' \n')"
  export MODBUSLY_TOKEN
  if [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
    echo "::add-mask::$MODBUSLY_TOKEN"
  fi
  TMP_DIR="$(mktemp -d)"
  trap cleanup EXIT

  if ((BUILD)); then
    "$REPO_ROOT/scripts/podman-pull.sh" --containerfile "$REPO_ROOT/Containerfile"
    echo "==> Building $IMAGE"
    podman build --format docker --build-arg "VERSION=$VERSION" --tag "$IMAGE" "$REPO_ROOT"
  fi
  "$REPO_ROOT/scripts/podman-pull.sh" --containerfile "$REPO_ROOT/internal/interop/pymodbus/Containerfile"
  echo "==> Building the PyModbus test server"
  podman build --format docker --quiet --tag "$PYMODBUS_IMAGE" "$REPO_ROOT/internal/interop/pymodbus" >/dev/null

  check_image
  check_refused_configurations

  local lan_ip host_ip
  lan_ip="$(detect_lan_ip)"
  host_ip="$(host_gateway_ip)"

  echo "==> Starting the PyModbus test server on an internal network"
  podman network create "$PREFIX-net" >/dev/null
  podman network create --internal "$PREFIX-isolated" >/dev/null
  podman run --detach --name "$PREFIX-pymodbus" --network "$PREFIX-isolated" --network-alias pymodbus \
    --read-only --cap-drop ALL --security-opt no-new-privileges:true --memory 256m --pids-limit 64 \
    "$PYMODBUS_IMAGE" >/dev/null
  wait_healthy "$PREFIX-pymodbus"

  # A second server reached through the host's addresses, as a device or
  # simulator on the host or the LAN would be. Native services on
  # the host are reached the same way, but a host firewall may drop
  # connections from containers to them (docs/podman.md).
  local host_modbus="" lan_modbus="" publish=()
  [[ -n "$host_ip" ]] && publish+=(--publish "$host_ip::5020")
  [[ -n "$lan_ip" ]] && publish+=(--publish "$lan_ip::5020")
  if ((${#publish[@]})); then
    echo "==> Starting a PyModbus test server published on ${host_ip:-} ${lan_ip:-}"
    podman run --detach --name "$PREFIX-pymodbus-host" "${publish[@]}" \
      --read-only --cap-drop ALL --security-opt no-new-privileges:true --memory 256m --pids-limit 64 \
      "$PYMODBUS_IMAGE" >/dev/null
    wait_healthy "$PREFIX-pymodbus-host"
    local ports
    ports="$(podman port "$PREFIX-pymodbus-host" 5020/tcp)"
    if [[ -n "$host_ip" ]]; then
      host_modbus="host.containers.internal:$(grep -F "$host_ip:" <<<"$ports" | head -1 | cut -d: -f2)"
    fi
    if [[ -n "$lan_ip" ]]; then
      lan_modbus="$(grep -F "$lan_ip:" <<<"$ports" | head -1)"
    fi
  fi

  echo "==> Starting $IMAGE on 127.0.0.1:$PORT"
  podman volume create "$PREFIX-data" >/dev/null
  run_modbusly "$PREFIX" "127.0.0.1:$PORT" --volume "$PREFIX-data:/data"
  podman network connect "$PREFIX-isolated" "$PREFIX"
  wait_healthy "$PREFIX"
  echo "    ok: healthy (modbusly healthcheck)"
  # podman top names the user from the image's /etc/passwd: in distroless,
  # nonroot is user 65532.
  expect_eq "process user" "$(podman top "$PREFIX" user comm | awk 'NR == 2 { print $1, $2 }')" "nonroot modbusly"
  expect_eq "read-only root file system" "$(podman inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$PREFIX")" "true"
  local logs
  logs="$(podman logs "$PREFIX" 2>&1)"
  [[ "$logs" == *"serving on the network"* ]] || fail "the log lacks the exposure warning"
  [[ "$logs" == *"token=<your token>"* && "$logs" != *"$MODBUSLY_TOKEN"* ]] || fail "the log does not hide the launch token"
  echo "    ok: log warns about network exposure and does not show the token"
  if [[ -n "$lan_ip" ]]; then
    expect_eq "request to the LAN address of a loopback-published port" "$(http_code "http://$lan_ip:$PORT/")" "000"
  fi

  echo "==> Running the HTTP and Modbus checks (go test -tags podman)"
  echo "    container network: pymodbus:5020; host: ${host_modbus:-skipped}; LAN: ${lan_modbus:-skipped}"
  (cd "$REPO_ROOT" && MODBUSLY_PODMAN_URL="http://127.0.0.1:$PORT" MODBUSLY_PODMAN_TOKEN="$MODBUSLY_TOKEN" \
    MODBUSLY_PODMAN_MODBUS="pymodbus:5020" MODBUSLY_PODMAN_VERSION="$VERSION" \
    MODBUSLY_PODMAN_HOST_MODBUS="$host_modbus" MODBUSLY_PODMAN_LAN_MODBUS="$lan_modbus" \
    go test -tags podman -count=1 -run '^TestPodman' -v ./cmd/modbusly)

  echo "==> Checking shutdown with open Modbus connections"
  local start elapsed
  start="$(date +%s%N)"
  podman stop --time 10 "$PREFIX" >/dev/null
  elapsed=$((($(date +%s%N) - start) / 1000000))
  expect_eq "exit code after podman stop" "$(podman inspect -f '{{.State.ExitCode}}' "$PREFIX")" "0"
  ((elapsed < 5000)) || fail "podman stop took ${elapsed} ms, want less than 5000"
  echo "    ok: stopped in ${elapsed} ms"
  podman logs "$PREFIX" 2>&1 | grep -q 'Modbusly stopped' || fail "the log lacks 'Modbusly stopped'"
  echo "    ok: log ends with 'Modbusly stopped'"

  echo "==> Checking that the saved device survives a restart"
  podman start "$PREFIX" >/dev/null
  wait_healthy "$PREFIX"
  podman cp "$PREFIX:/data/devices.json" - | tar -xOf - | grep -q '"Podman smoke"' ||
    fail "/data/devices.json lacks the saved device"
  echo "    ok: /data/devices.json holds the saved device"

  if [[ -n "$lan_ip" ]]; then
    check_lan_ui "$lan_ip"
  else
    echo "==> LAN checks skipped: no LAN address (MODBUSLY_SMOKE_LAN_IP)"
  fi
  echo "==> All Podman checks passed"
}

main "$@"

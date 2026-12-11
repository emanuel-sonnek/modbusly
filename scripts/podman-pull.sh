#!/usr/bin/env bash
set -euo pipefail

# Pulls container images with Podman and retries a failed pull, so that a
# short outage of a registry (for example a 504 from Docker Hub) does not
# fail a CI run. Images that are already present are not pulled again. The
# scripts and CI call it before the first use of an image; podman build and
# podman run then find the image locally.
#
# Usage: scripts/podman-pull.sh [--containerfile FILE]... [IMAGE...]
#   IMAGE                   an image reference, ideally pinned by digest
#   --containerfile FILE    also pull every image a FROM line of FILE names
#                           (stage names and references with variables are
#                           skipped)
# Needs: Podman 4.9 or later.
# Environment: MODBUSLY_PULL_ATTEMPTS, attempts per image (default 4); the
# waits between them are 10, 30 and then 60 seconds.
# Exit codes: 0 every image is present; 1 a pull failed on every attempt or
# Podman is missing; 2 usage error.

usage() {
  sed -n '4,19p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

fail() {
  echo "error: $*" >&2
  exit 1
}

# from_images FILE prints the image of each FROM line of FILE that names a
# registry path, skipping flags such as --platform, stage names and
# references that contain a build variable.
from_images() {
  awk '
    toupper($1) == "FROM" {
      for (i = 2; i <= NF; i++) {
        if ($i ~ /^--/) continue
        if ($i ~ /\// && $i !~ /\$/) print $i
        break
      }
    }
  ' "$1"
}

# pull IMAGE pulls IMAGE unless it is present, retrying with growing waits.
pull() {
  local image="$1" attempt
  local -a waits=(10 30 60)
  if podman image exists "$image"; then
    return 0
  fi
  for ((attempt = 1; attempt <= ATTEMPTS; attempt++)); do
    echo "==> Pulling $image (attempt $attempt of $ATTEMPTS)"
    if podman pull --quiet "$image" >/dev/null; then
      return 0
    fi
    if ((attempt < ATTEMPTS)); then
      local wait="${waits[attempt - 1]:-${waits[-1]}}"
      echo "    pull failed; retrying in ${wait}s" >&2
      sleep "$wait"
    fi
  done
  fail "could not pull $image after $ATTEMPTS attempts"
}

main() {
  local -a images=()
  while (($#)); do
    case "$1" in
      -h | --help)
        usage
        exit 0
        ;;
      --containerfile)
        (($# >= 2)) || {
          usage >&2
          exit 2
        }
        [[ -f "$2" ]] || fail "no such Containerfile: $2"
        local image
        while IFS= read -r image; do
          images+=("$image")
        done < <(from_images "$2")
        shift 2
        ;;
      -*)
        usage >&2
        exit 2
        ;;
      *)
        images+=("$1")
        shift
        ;;
    esac
  done
  ((${#images[@]})) || {
    usage >&2
    exit 2
  }

  ATTEMPTS="${MODBUSLY_PULL_ATTEMPTS:-4}"
  [[ "$ATTEMPTS" =~ ^[1-9][0-9]*$ ]] || fail "MODBUSLY_PULL_ATTEMPTS must be a positive integer, got '$ATTEMPTS'"
  readonly ATTEMPTS
  command -v podman >/dev/null || fail "podman is not installed"

  local image
  for image in "${images[@]}"; do
    pull "$image"
  done
}

main "$@"

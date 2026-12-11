#!/usr/bin/env bash
set -euo pipefail

# Builds the release image for linux/amd64 and linux/arm64 with Podman from
# the Containerfile and checks it against the release archives GoReleaser
# wrote: the /modbusly of each platform must equal the binary of the archive
# byte for byte, and /licenses must hold the archive's LICENSE and
# THIRD_PARTY_NOTICES.md. With --push it then combines the two checked
# images into one manifest list, pushes it under the version tags and checks
# that the registry holds both platforms. The release workflow runs it
# without --push for every build and with --push only on a release tag
# (docs/releasing.md).
#
# Usage: scripts/release-image.sh [--help] [--push]
# Environment:
#   VERSION   release version without "v" (required), as in dist/metadata.json
#   DIST      GoReleaser output directory (default: dist)
#   IMAGE     image name for --push, for example ghcr.io/emanuel-sonnek/modbusly
#   SOURCE    repository URL for the image's org.opencontainers.image.source
#             label (default: the Containerfile's)
# Needs: Podman 4.9 or later, git, tar, cmp; jq for --push.
# Tags pushed: VERSION; for a version without pre-release also MAJOR.MINOR
# and latest. Log in to the registry before --push (podman login).
# Exit codes: 0 success, 1 missing tool or input, failed build, check or
# push, 2 usage error.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly REPO_ROOT
readonly ARCHES=(amd64 arm64)
readonly LOCAL_NAME="localhost/modbusly-release"
readonly SEMVER='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$'

WORK_DIR=""

usage() {
  sed -n '4,26p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

fail() {
  echo "error: $*" >&2
  exit 1
}

require() {
  command -v "$1" >/dev/null 2>&1 || fail "$1 is required"
}

cleanup() {
  if [[ -n "$WORK_DIR" && -d "$WORK_DIR" ]]; then
    rm -rf "$WORK_DIR"
  fi
}

# build ARCH builds the image of linux/ARCH as $LOCAL_NAME:$VERSION-ARCH.
# The build stages run on the build machine's platform and cross-compile,
# and the runtime stage only copies files, so no emulation is needed.
# --format docker keeps the HEALTHCHECK, which the OCI format drops.
build() {
  local arch="$1" revision
  revision="$(git -C "$REPO_ROOT" rev-parse HEAD)"
  local labels=(--label "org.opencontainers.image.revision=$revision")
  if [[ -n "${SOURCE:-}" ]]; then
    labels+=(--label "org.opencontainers.image.source=$SOURCE")
  fi
  podman build --format docker --platform "linux/$arch" \
    --build-arg VERSION="$VERSION" "${labels[@]}" \
    --tag "$LOCAL_NAME:$VERSION-$arch" "$REPO_ROOT"
}

# extract ARCH writes the file system of the linux/ARCH image to
# $WORK_DIR/image/linux_ARCH.
extract() {
  local arch="$1" container
  local rootfs="$WORK_DIR/image/linux_$arch"
  mkdir -p "$rootfs"
  container="$(podman create --platform "linux/$arch" "$LOCAL_NAME:$VERSION-$arch")"
  podman export "$container" | tar -xf - -C "$rootfs"
  podman rm "$container" >/dev/null
}

# check_platform ARCH compares the image's files of linux/ARCH with the
# release archive.
check_platform() {
  local arch="$1"
  local name="modbusly_${VERSION}_linux_${arch}"
  local archive="$DIST/$name.tar.gz"
  local rootfs="$WORK_DIR/image/linux_$arch"
  [[ -f "$archive" ]] || fail "$archive is missing"
  [[ -f "$rootfs/modbusly" ]] || fail "the linux/$arch image has no /modbusly"

  mkdir -p "$WORK_DIR/archive"
  tar -xzf "$archive" -C "$WORK_DIR/archive"
  cmp -s "$rootfs/modbusly" "$WORK_DIR/archive/$name/modbusly" ||
    fail "linux/$arch: the image's /modbusly differs from the binary in $name.tar.gz"
  local file
  for file in LICENSE THIRD_PARTY_NOTICES.md; do
    cmp -s "$rootfs/licenses/$file" "$WORK_DIR/archive/$name/$file" ||
      fail "linux/$arch: the image's /licenses/$file differs from $name.tar.gz"
  done
  echo "==> linux/$arch: /modbusly and /licenses equal $name.tar.gz"
}

push() {
  [[ -n "${IMAGE:-}" ]] || fail "IMAGE is required with --push"
  # Lower case, with an optional registry port but no tag.
  [[ "$IMAGE" =~ ^[a-z0-9][a-z0-9._/:-]*[a-z0-9]$ && "${IMAGE##*/}" != *:* ]] ||
    fail "invalid IMAGE '$IMAGE'; use a lower-case name without tag"
  require jq

  local tags=("$VERSION")
  if [[ "$VERSION" != *-* ]]; then
    tags+=("${VERSION%.*}" latest)
  fi

  # The manifest list holds exactly the images checked above. It stays in
  # the Docker format of its images: the OCI format would need images
  # without HEALTHCHECK. Title, description, source and licenses are labels
  # of each image (Containerfile).
  local list="$LOCAL_NAME:$VERSION"
  podman manifest rm "$list" >/dev/null 2>&1 || true
  podman manifest create "$list" >/dev/null
  local arch
  for arch in "${ARCHES[@]}"; do
    podman manifest add "$list" "containers-storage:$LOCAL_NAME:$VERSION-$arch" >/dev/null
  done

  local tag
  for tag in "${tags[@]}"; do
    echo "==> Pushing $IMAGE:$tag (linux/amd64, linux/arm64)"
    podman manifest push --all --format v2s2 "$list" "docker://$IMAGE:$tag"
  done

  local platforms
  # Without a transport, podman manifest inspect reads the registry when no
  # local image has that name; this script creates none.
  platforms="$(podman manifest inspect "$IMAGE:$VERSION" |
    jq -r '[.manifests[].platform | "\(.os)/\(.architecture)"] | join(" ")')"
  for arch in "${ARCHES[@]}"; do
    [[ " $platforms " == *" linux/$arch "* ]] || fail "$IMAGE:$VERSION has no linux/$arch image (found: $platforms)"
  done
  echo "==> $IMAGE:$VERSION holds linux/amd64 and linux/arm64"
}

main() {
  local do_push=false
  case "${1:-}" in
    "") ;;
    --push) do_push=true ;;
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
  if [[ $# -gt 1 ]]; then
    echo "error: too many arguments" >&2
    usage >&2
    exit 2
  fi

  require podman
  require git
  [[ -n "${VERSION:-}" ]] || fail "VERSION is required, for example 1.2.3"
  # Image tags cannot carry SemVer build metadata (+...).
  [[ "$VERSION" =~ $SEMVER ]] || fail "invalid VERSION '$VERSION'; want MAJOR.MINOR.PATCH[-PRERELEASE]"
  DIST="${DIST:-$REPO_ROOT/dist}"
  [[ -d "$DIST" ]] || fail "$DIST is missing; run GoReleaser first"

  WORK_DIR="$(mktemp -d)"
  trap cleanup EXIT

  local arch
  for arch in "${ARCHES[@]}"; do
    echo "==> Building linux/$arch (version $VERSION)"
    build "$arch"
    extract "$arch"
    check_platform "$arch"
  done

  if [[ "$do_push" == true ]]; then
    push
  fi
}

main "$@"

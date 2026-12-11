---
status: accepted
---

# Podman as the container tool

Modbusly ships an optional container image, and its tests start containers: the PyModbus and libmodbus interoperability servers, the Playwright end-to-end run and the smoke test of the production image. Until now all of this used Docker: Docker Engine, Docker Compose, `docker buildx` with BuildKit, and the documentation told users to install Docker.

Modbusly switches to **Podman** for building and running containers, in scripts, CI workflows, Compose files and documentation. Podman is open source (Apache-2.0), costs no license fee in any setting (Docker Desktop needs a paid subscription in larger organizations), runs rootless and daemonless, and is available on Linux and, through `podman machine`, on Windows and macOS: the three platforms Modbusly supports.

The image itself stays a standard container image in GHCR. Any OCI-compatible runtime can still run it; the documentation describes Podman only.

## Considered options

- **Keep Docker.** Familiar and well supported in CI, but Docker Desktop's license terms make it a cost for Windows and macOS users in organizations, and the daemon runs as root by default.
- **Support both, documented side by side.** Every guide and script would carry two variants that must be tested separately; the project has no need that only Docker meets.
- **Podman only** (chosen). One toolchain, open source and free on every supported platform, rootless by default.

## Consequences

- Build files are named `Containerfile` and `.containerignore`, Podman's native names.
- `podman build` keeps a `HEALTHCHECK` only in the Docker image format, so images that have one are built with `--format docker`. This is an image format, not a dependency on Docker.
- Containers reach services on the host as `host.containers.internal`; under `podman machine` the name is resolved by Podman's own DNS.
- Compose files run with `podman compose` and the `podman-compose` provider.
- Multi-platform release images are built with `podman build --platform …`, collected in a manifest list and pushed with `podman manifest push`, replacing `docker buildx` and its pinned BuildKit image. Podman 4.9 cannot annotate the index, so the list is pushed in the Docker v2 schema 2 format and the OCI metadata (title, description, source, licenses) travels as labels of each image.
- Podman 4.9 is the oldest supported version (Ubuntu 24.04 and its GitHub runner ship 4.9.3). It rejects `HEALTHCHECK --start-interval` (Buildah 1.37, Podman 5.2) and `--add-host …:host-gateway` (Podman 5.3), so the build files and scripts use neither; Podman adds `host.containers.internal` by itself.
- The project conventions in [development](../development.md#project-conventions) state the Podman rules every script, workflow and document follows.
- The switch was done in steps; no part of the build, the tests or the release uses Docker any more.

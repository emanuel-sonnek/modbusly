# Production image of Modbusly: one static Go binary (CGO_ENABLED=0) with the
# web interface embedded, on distroless static as a non-root user. No shell,
# Node.js, Python or libmodbus in the runtime image. Usage, configuration
# and security: docs/podman.md.
#
#   podman build --format docker -t modbusly .
#   podman build --format docker --build-arg VERSION=v1.2.3 -t modbusly:v1.2.3 .
#
# --format docker keeps the HEALTHCHECK below; the default OCI image format
# has no health check and Podman drops it with a warning.

# Frontend: the build output is platform-independent, so it is built once on
# the build machine's platform. Node.js 24.22.1 (.nvmrc) on Debian trixie,
# pinned by digest.
FROM --platform=$BUILDPLATFORM docker.io/library/node:24.22.1-trixie-slim@sha256:89c5244bc22a9bc3287d89ebc7e49b9cb5bb84cd40e6175ac3421d5a9f68b95a AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json web/.npmrc ./
# web/.npmrc disables install scripts and enforces the engines field.
RUN --mount=type=cache,target=/root/.npm \
    npm ci --no-audit --no-fund
COPY web/ ./
# Writes to /src/internal/webui/dist (outDir in web/vite.config.ts).
RUN npm run build

# Backend: cross-compiled on the build machine's platform for the target
# platform. Go 1.27.5 (toolchain line of go.mod) on Debian trixie, pinned by
# digest.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27.5-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c AS backend
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
# Never download another toolchain; the image's must match go.mod.
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod LICENSE ./
COPY scripts/third-party-notices.sh scripts/
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=frontend /src/internal/webui/dist/ internal/webui/dist/
# The version becomes part of -ldflags, so it is restricted to characters
# that cannot split or inject linker flags (as in scripts/build.sh).
RUN --mount=type=cache,target=/root/.cache/go-build \
    case "$VERSION" in \
      "" | [!0-9A-Za-z]* | *[!0-9A-Za-z._+-]*) \
        echo "invalid VERSION '$VERSION'; use letters, digits and . _ + -" >&2; exit 1 ;; \
    esac && \
    GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -tags embedui -trimpath \
      -ldflags "-s -w -X main.version=$VERSION" -o /out/modbusly ./cmd/modbusly && \
    mkdir /out/data /out/licenses && \
    cp LICENSE /out/licenses/ && \
    scripts/third-party-notices.sh /out/licenses/THIRD_PARTY_NOTICES.md

# Runtime: distroless static (CA certificates, /etc/passwd with the nonroot
# user 65532, no shell), Debian 13, pinned by digest.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:18f4cc26c9ffa7f20a359298be7deadac5c607c8e03a02b8119f1a5fc2f82c99
ARG VERSION=dev
LABEL org.opencontainers.image.title="Modbusly" \
      org.opencontainers.image.description="Graphical Modbus TCP client and diagnostic tool" \
      org.opencontainers.image.source="https://github.com/emanuel-sonnek/modbusly" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="$VERSION"
COPY --from=backend /out/modbusly /modbusly
# Modbusly's license and those of the Go standard library and the npm
# packages compiled into it.
COPY --from=backend /out/licenses/ /licenses/
# Saved devices; mount a volume here to keep them.
COPY --from=backend --chown=65532:65532 --chmod=0700 /out/data /data
# Inside the container the server listens on every interface of the
# container; the container network and the published port are the boundary
# (docs/podman.md). Requests still need the launch token.
ENV MODBUSLY_LISTEN=0.0.0.0:7502 \
    MODBUSLY_CONFIG_DIR=/data
USER 65532:65532
EXPOSE 7502
# Checks the address in MODBUSLY_LISTEN. No --start-interval: Podman before
# 5.2 (Buildah 1.37) rejects it, and Ubuntu 24.04 ships Podman 4.9.
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD ["/modbusly", "healthcheck"]
ENTRYPOINT ["/modbusly"]
# Serving on a non-loopback address needs this flag; whoever replaces the
# command decides again whether to pass it.
CMD ["--allow-remote"]

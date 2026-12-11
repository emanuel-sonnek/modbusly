# Development

How to build, run and check Modbusly from source. Modbusly is a developer preview (see the [README](../README.md) for what it does).

## Prerequisites

| Tool | Version | Notes |
| --- | --- | --- |
| Go | 1.27 | `go.mod` names `toolchain go1.27.5`; with the default `GOTOOLCHAIN=auto`, an older 1.27 release downloads it automatically |
| Node.js | 24 LTS | Pinned in [`.nvmrc`](../.nvmrc); `web/package.json` accepts `>=24.11.0 <25` and npm refuses other versions (`engine-strict`) |
| npm | 11 (bundled with Node.js 24) | |
| Git, Bash | any current | `scripts/build.sh` runs on Linux, macOS and Windows (WSL or Git Bash) |
| Podman | 4.9 or later | Only for the interoperability and end-to-end tests ([`testing.md`](testing.md)), the image smoke test, shellcheck and hadolint; tested on Linux ([installing Podman](podman.md#install-podman)) |

Node.js is needed only to build the frontend. The built binary needs neither Node.js nor any other runtime.

## Build

From a clean checkout:

```sh
scripts/build.sh
bin/modbusly
```

`scripts/build.sh` runs `npm ci` and `npm run build` in `web/`, then compiles `bin/modbusly` (`bin/modbusly.exe` on Windows) with `CGO_ENABLED=0`, `-trimpath` and the build tag `embedui`. Environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `VERSION` | `git describe --tags --always --dirty`, or `dev` | Version stamped into the binary (`-X main.version`) |
| `OUTPUT` | `bin/modbusly` | Output path |
| `GOOS`, `GOARCH` | this machine | Cross-compile, for example `GOOS=windows GOARCH=arm64 scripts/build.sh` |

Without Bash (Windows PowerShell), run the same steps by hand:

```powershell
cd web; npm ci; npm run build; cd ..
$env:CGO_ENABLED = "0"
go build -tags embedui -trimpath -ldflags "-s -w -X main.version=dev" -o bin\modbusly.exe .\cmd\modbusly
```

## Run

```sh
bin/modbusly                           # serves 127.0.0.1:7502 and prints the launch URL
bin/modbusly --listen 127.0.0.1:8080   # another port
bin/modbusly --listen [::1]:7502       # IPv6 loopback
bin/modbusly --config-dir /tmp/mb-dev  # keep devices away from your own device file
bin/modbusly version                   # version and whether the web interface is embedded
bin/modbusly --help
```

At startup Modbusly prints a launch URL such as `http://127.0.0.1:7502/session?token=…` on stderr. Opening it starts a session (a cookie) and redirects to the web interface; the HTTP API answers `401` without one. The token changes on every start; set a fixed one with the environment variable `MODBUSLY_TOKEN` (at least 32 characters) when that is more convenient, for example while developing. The API is described in [`api.md`](api.md); for manual calls with `curl`, keep the cookie and send the `Origin` header:

```sh
curl -c jar -b jar -L "http://127.0.0.1:7502/session?token=$MODBUSLY_TOKEN"
curl -b jar -H 'Origin: http://127.0.0.1:7502' -H 'Content-Type: application/json' \
  -d '{"host":"192.0.2.10","unitId":1}' http://127.0.0.1:7502/api/v1/connections
```

Without `--allow-remote` only loopback addresses (`127.0.0.0/8`, `::1`, `localhost`) are accepted. Serving on the network needs `--listen <address:port> --allow-remote` and, for host names that point to this machine or a reverse proxy, `--allowed-host <name>`; read the exposure section of [`security.md`](security.md#network-exposure) first. The default port 7502 is still provisional. If the port is in use, Modbusly exits with an error instead of choosing another port. Stop the server with Ctrl+C: it closes every Modbus connection and finishes open requests for up to 5 seconds.

Devices are saved in `devices.json` in the user configuration directory (the path is logged at startup); while developing, `--config-dir` points Modbusly at a scratch directory instead ([`devices.md`](devices.md)). The end-to-end tests always use a temporary one.

## How the frontend is embedded

- Vite builds `web/` into `internal/webui/dist/`. That directory is generated, git-ignored and never committed.
- `internal/webui` embeds `dist/` only when built with `-tags embedui`. Without the tag it embeds a committed placeholder page (`internal/webui/placeholder/`), so `go build ./...`, `go vet ./...` and `go test ./...` work on a clean checkout without Node.js. A binary built that way logs a warning at startup, `modbusly version` reports `web interface: not included`, and the browser shows a page explaining how to build the real one.
- A build with `-tags embedui` fails if `internal/webui/dist/` does not exist, so a release build cannot ship the placeholder by accident.
- `internal/webui` serves files under `assets/` (content-hashed by Vite) with a one-year immutable cache, everything else with `Cache-Control: no-cache`. Paths without a file extension that match no file return `index.html` for client-side routing; missing files with an extension return 404. Paths under `/api/` never fall back to the web interface.

## Frontend development

```sh
MODBUSLY_TOKEN=dev-token-of-at-least-32-characters bin/modbusly   # the backend, in a second terminal
cd web
npm ci
npm run dev      # Vite dev server on http://localhost:5173/ with hot reload
```

Open `http://localhost:5173/session?token=<the token>` once to start a session. The dev server forwards `/api/` and `/session` to the backend at `http://127.0.0.1:7502` (set `MODBUSLY_DEV_BACKEND` for another address). Because the backend accepts only its own `Host` and `Origin`, the proxy rewrites both, but `Origin` only for requests from the dev server's own pages; requests with any other `Origin` reach the backend unchanged and are refused as usual. This applies to the dev server only; the built binary serves the UI and the API from one origin.

| Script | Purpose |
| --- | --- |
| `npm run typecheck` | `tsc -b`: strict type checking of the app and the Vite config |
| `npm run lint` | ESLint with typescript-eslint (strict, type-checked) and the React Hooks rules; warnings fail |
| `npm test` | Vitest component and unit tests (jsdom, Testing Library) and the contrast test of the design tokens |
| `npm run build` | Type check, then production build into `internal/webui/dist/` |

End-to-end tests run against the built binary with `scripts/e2e.sh` ([`testing.md`](testing.md#end-to-end-tests)).

Source layout: [architecture](architecture.md#frontend). shadcn/ui is configured in `web/components.json` (style `radix-vega`, CSS variables in `web/src/index.css`). Add components with the shadcn CLI (`npx shadcn@4.14.0 add <name>`), then adapt them: the generated focus rings use a half-transparent ring, which misses the 3:1 contrast of the design system, so components rely on the global `:focus-visible` outline instead; status colours come from the tokens of [`ux/design-system.md`](ux/design-system.md). The variants the components need from shadcn's own stylesheet (`data-open`, `data-closed`, `data-disabled`) are copied into `web/src/index.css` instead of depending on the `shadcn` package, which is the CLI. Modal Radix overlays (Dialog, AlertDialog, Sheet, modal menus) inject a `<style>` element that the Content-Security-Policy blocks: use non-modal variants, or `web/src/components/modal-dialog.tsx` (native `<dialog>` with `showModal()`) for a modal confirmation, and run the end-to-end tests, which fail on CSP violations. jsdom has no `showModal()`; `web/src/test/setup.ts` provides a stand-in for component tests, so the inert page and the focus trap are verified only end to end.

## Checks

Run before every commit. The [CI workflow](../.github/workflows/ci.yml) runs the same checks on every pull request, Linux only, and on all three systems weekly, on demand and before a release ([`testing.md`](testing.md#continuous-integration) lists its jobs and platforms); running them locally first saves a round trip.

```sh
gofmt -l .                            # must print nothing
go mod tidy -diff                     # must print nothing
go vet ./...
go test ./...                         # placeholder build
(cd web && npm ci && npm run typecheck && npm run lint && npm test && npm run build)
scripts/e2e.sh                        # needs bin/modbusly with the embedded UI and Podman
go vet -tags embedui ./...
go test -tags embedui ./...           # also checks that index.html and its assets are embedded
go test -race ./...                   # needs cgo, for tests only
go vet -tags interop_pymodbus,interop_libmodbus ./...  # compiles both interoperability suites
```

The further checks of CI, with the tool versions the workflow pins:

```sh
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -tags interop_pymodbus,interop_libmodbus,smoke,podman,release ./...
go vet -tags smoke,podman,release ./cmd/modbusly
GOOS=windows go vet ./... && GOOS=darwin go vet ./...
(cd web && npm audit --omit=dev && npm audit --audit-level=high)
scripts/cross-build.sh                # six targets, CGO_ENABLED=0; needs internal/webui/dist
MODBUSLY_SMOKE_BIN="$PWD/bin/cross/modbusly-linux-amd64" go test -tags smoke -run '^TestSmoke' ./cmd/modbusly
PODMAN_COMPOSE_PROVIDER=podman-compose podman compose -f compose.yaml config --quiet
scripts/podman-smoke.sh               # builds and tests the production image (docs/podman.md)
scripts/check-docs.sh                 # relative links and anchors in the documentation
scripts/third-party-notices.sh bin/THIRD_PARTY_NOTICES.md   # license notices; needs internal/webui/dist
podman run --rm -v "$PWD:/mnt:ro" -w /mnt docker.io/koalaman/shellcheck:v0.11.0 -x scripts/*.sh
podman run --rm -i docker.io/hadolint/hadolint:v2.16.1 hadolint --failure-threshold warning - < Containerfile   # likewise for internal/interop/*/Containerfile
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12   # uses shellcheck when it is on PATH
```

On amd64 Linux, `MODBUSLY_SMOKE_BIN` may also point at `bin/modbusly` from `scripts/build.sh`; on other machines use the binary of your own platform from `bin/cross/`. The smoke test needs an absolute path.

When a change touches the build, the Containerfile or the release configuration, run the release dry run of [releasing](releasing.md#making-a-release): GoReleaser into `dist/`, `release_test.go` on the archives and `scripts/release-image.sh`.

When a change touches the Modbus client or codecs, also run the interoperability tests against PyModbus and libmodbus; they need Podman ([`testing.md`](testing.md)):

```sh
scripts/interop-pymodbus.sh
scripts/interop-libmodbus.sh
```

The protocol decoders have Go native fuzz targets (`go test -list Fuzz ./internal/...` lists them). `go test` runs their seed corpora; to fuzz one, run it on its own, for example:

```sh
go test -run '^$' -fuzz '^FuzzReadADU$' -fuzztime 60s ./internal/modbus/mbap
```

A failing input is saved under the package's `testdata/fuzz/` and then runs as a regular test; commit it together with the fix.

`go.mod` excludes `web/` from `./...`, because some npm packages contain Go files.

## Reproducible builds and dependencies

- `web/package-lock.json` is committed and `npm ci` installs exactly what it lists. `web/.npmrc` records exact versions (`save-exact`), enforces the Node.js version (`engine-strict`) and runs no install scripts (`ignore-scripts`; no current dependency needs one).
- Building the same sources twice produces byte-identical files in `internal/webui/dist/`; Go builds use `-trimpath`. Release builds also use `-buildvcs=false` and take file times from the commit, so two release builds of a tag produce identical archives and checksums, and the image built by the `Containerfile` contains the same binaries as the Linux archives (the release workflow checks both; [releasing](releasing.md)).
- `npm run build` also writes `third-party-licenses.md` into `internal/webui/dist/`: the licenses of every npm package bundled into the web interface (Vite's `build.license`, plus `tailwindcss` and `tw-animate-css`, which reach the build through CSS and which a small plugin in `vite.config.ts` appends). It is embedded and served at `/third-party-licenses.md`; [`scripts/third-party-notices.sh`](../scripts/third-party-notices.sh) combines it with the Go license into the `THIRD_PARTY_NOTICES.md` of release archives and the image's `/licenses`. A new runtime dependency that reaches the build only through CSS must be added to that plugin.
- Release tooling: GoReleaser v2.19.0 (`go install github.com/goreleaser/goreleaser/v2@v2.19.0`, needs Go 1.27.5) and, in the release workflow, the runner's Podman; neither enters a binary.
- Windows binaries carry an icon and version information (Explorer, task bar). [`scripts/windows-resources.sh`](../scripts/windows-resources.sh) generates them from [`winres/`](../winres/) with go-winres v0.3.3 (`go run github.com/tc-hib/go-winres@v0.3.3`, no cgo) into `cmd/modbusly/rsrc_windows_*.syso` (not committed); `scripts/build.sh`, `scripts/cross-build.sh` and GoReleaser run it. The icon is the favicon of the web interface (`winres/icon.svg`); after changing it, render `winres/icon-*.png` again at 16 to 256 px.
- The backend uses the Go standard library only; `scripts/cross-build.sh` and the smoke test fail if a binary links any module dependency. The CI tools (govulncheck, staticcheck, actionlint, shellcheck, hadolint) run only in CI or by hand and never enter `go.mod` or a binary.
- Frontend dependencies and why they are needed (test and build packages are `devDependencies`; CI fails if one of them appears in the production tree, `npm ls --omit=dev`):

| Package | Kind | Reason |
| --- | --- | --- |
| `react`, `react-dom` | runtime | UI framework |
| `cn` | runtime | `cn()` class merging used by shadcn/ui components (published by shadcn; replaces `clsx` + `tailwind-merge`) |
| `vite`, `@vitejs/plugin-react`, `typescript`, `@types/react`, `@types/react-dom`, `@types/node` | build | Bundling and type checking |
| `tailwindcss`, `@tailwindcss/vite` | build | Styling (Tailwind CSS v4) |
| `eslint`, `@eslint/js`, `typescript-eslint`, `eslint-plugin-react-hooks`, `globals` | build | Linting, Rules of Hooks |
| `radix-ui` | runtime | Accessible primitives behind the shadcn/ui components (menu, tooltip, collapsible, label, slot, radio group) |
| `class-variance-authority` | runtime | Variants of the shadcn/ui components |
| `tw-animate-css` | runtime (CSS only) | Enter and exit animations the shadcn/ui components use; disabled with `prefers-reduced-motion` |
| `lucide-react` | runtime | Icons of the status language and the controls |
| `@tanstack/react-query` | runtime | Server state: connection list, status, mutations |
| `@tanstack/react-table` | runtime | Headless results table of the reading workflow (v9; brings `@tanstack/table-core`, `@tanstack/store`, `@tanstack/react-store` and `use-sync-external-store`, all MIT) |
| `vitest`, `jsdom`, `@testing-library/react`, `@testing-library/dom`, `@testing-library/user-event`, `@testing-library/jest-dom` | test | Component tests |
| `@playwright/test`, `@axe-core/playwright` | test | End-to-end tests and automated accessibility checks |

## Project conventions

These rules apply to every change, in code, scripts, CI and documentation.

- **Specification first.** The _MODBUS Application Protocol Specification V1.1b3_ and the _MODBUS Messaging on TCP/IP Implementation Guide V1.0b_ ([modbus.org](https://www.modbus.org/modbus-specifications)) are normative. Code comments and tests cite the section a behaviour derives from. Validate every frame field and limit, handle exception responses and timeouts explicitly, and test against the specification before adding UI features. Interoperability is verified against independent Modbus TCP servers, never only against a server written in this repository ([testing](testing.md)).
- **Backend and frontend stay separate.** Modbus framing, encoding and decoding live in Go; the web interface talks to the backend only through the documented [HTTP API](api.md).
- **Pure Go.** The Modbus TCP protocol is implemented in Go with no native library, and production builds use `CGO_ENABLED=0`.
- **Minimal dependencies.** Prefer the Go standard library. Every new Go or npm dependency needs a reason, recorded in the [dependency table](#reproducible-builds-and-dependencies).
- **Secure defaults.** The web interface binds to `127.0.0.1`; other interfaces need explicit configuration and are logged at startup. Every network operation has a timeout. Device writes happen only on an explicit user action and are never retried automatically. Connecting to private, link-local and loopback Modbus endpoints is the product's purpose, not SSRF; every byte from a Modbus server is untrusted and validated before it is decoded ([security](security.md)).
- **Containers with Podman.** Use Podman, not Docker, in scripts, CI and documentation ([ADR 0006](adr/0006-podman-as-the-container-tool.md)). Build files are named `Containerfile`, ignore files `.containerignore`, Compose files `compose.yaml`. Write image references fully qualified (`docker.io/library/…`). Build images that carry a `HEALTHCHECK` with `podman build --format docker`. The runtime image holds only the static binary on a distroless base, so health checks are a subcommand of the binary instead of `curl` ([Podman](podman.md)).
- **GitHub Actions.** Pin actions to the full commit SHA of a release, and test on Linux, Windows and macOS runners.
- **Shell scripts** start with `#!/usr/bin/env bash` and run on Linux, macOS and WSL; shellcheck checks them.
- **Commits** follow [Conventional Commits](https://www.conventionalcommits.org/) with a scope, for example `fix(modbus): …`; one commit holds one logical change.

## Troubleshooting

- **The browser shows "Web interface not included".** The binary was built without `-tags embedui`; build it with `scripts/build.sh`.
- **`cannot listen on 127.0.0.1:7502: … address already in use`.** Another program uses the port you chose with `--listen`, `MODBUSLY_LISTEN` or `config.json`; pass `--listen 127.0.0.1:<other port>` or change the file. Without any of them, Modbusly takes the next free port by itself.
- **`… is in use by a program that answers like Modbusly`.** A Modbusly started earlier probably still serves the default port; use its browser tab or the link in its window, or stop it first. If none runs, another program imitates it: choose another address with `--listen`.
- **The browser opens at every start.** Pass `--no-browser` or set `MODBUSLY_NO_BROWSER=1`; the tests and scripts in this repository do.
- **The API answers `401 session_required`.** Open the launch URL printed at startup; after a restart the old cookie is no longer valid. A second Modbusly instance on another port replaces the cookie of the first in the browser.
- **The API answers `421 host_not_allowed`.** The browser used a host name Modbusly does not accept; use the printed URL, or allow the name with `--allowed-host`.
- **The API answers `403 origin_required`.** A non-browser client sent a `POST`, `PATCH` or `DELETE` without an `Origin` header; add `-H 'Origin: http://127.0.0.1:7502'`.
- **`npm ci` fails with `EBADENGINE`.** Switch to Node.js 24 (`nvm use` reads `.nvmrc`).
- **No Node.js on the machine.** Run the npm steps in the official image, for example `podman run --rm --userns keep-id -e HOME=/tmp -v "$PWD:$PWD" -w "$PWD/web" docker.io/library/node:24.22.1-trixie-slim sh -c "npm ci && npm run build"` (rootless Podman; as root, use `-u "$(id -u):$(id -g)"` instead of `--userns keep-id`), then build the Go binary on the host with the `go build` command above.

# Validation report

**Status: final project audit of 2026-10-31, developer preview.** This report records what was checked before the first release, what passed, what could not be checked and what remains open. It claims no Modbus conformance and no Modbus Organization certification; the [compliance matrix](compliance.md) is the authority on protocol coverage.

The container checks of this audit ran with Docker, before Modbusly switched to Podman ([ADR 0006](adr/0006-podman-as-the-container-tool.md)); the scripts, CI and documentation now use Podman only ([`podman.md`](podman.md)).

Commit audited: `af020ef` plus the corrections of the audit itself (below). Every check below was executed and its output read, on one machine: Linux Mint 22.3 amd64, kernel 7.0.0-42, Go 1.27.3, Docker Engine 29.9.2 (buildx 0.38.1, Compose 5.6.1); Node.js 24.22.1 only in the `node:24.22.1-bookworm-slim` container; Playwright 1.64.1 in its pinned container. Nothing ran on Windows, macOS or arm64 hardware, and no GitHub Actions run could be inspected (the repository is private and the GitHub CLI was not signed in).

## Checks executed

| Area | Check | Result |
| --- | --- | --- |
| Go | `gofmt -l .`, `go mod tidy -diff` | Passed: no output |
| Go | `go vet ./...`; with `interop_pymodbus,interop_libmodbus`; with `smoke,docker,release` on `./cmd/modbusly`; with `embedui`; with `GOOS=windows` and `GOOS=darwin` | Passed |
| Go | staticcheck 2026.2.2, without and with `interop_pymodbus,interop_libmodbus,smoke,docker,release` | Passed: no findings |
| Go | govulncheck v1.9.0 | Passed: no vulnerabilities |
| Go | `go test -count=1 ./...` and `CGO_ENABLED=1 go test -race -count=1 ./...` | Passed: 10 packages with tests |
| Go | `go test -tags embedui ./cmd/... ./internal/webui` (with the freshly built frontend) | Passed |
| Protocol | Every Go fuzz target for 20 s (19 targets: codecs, MBAP framing, frame annotation, profile decoding) | Passed: no failing input |
| Interoperability | `scripts/interop-pymodbus.sh -v` against PyModbus 3.16.1 | Passed: 22 tests, 177 passing tests and subtests, none skipped |
| Interoperability | `scripts/interop-libmodbus.sh -v` against libmodbus 3.2.0 | Passed: 18 tests, 158 passing tests and subtests, none skipped |
| Frontend | `npm ci`; `npm audit --omit=dev`; `npm audit --audit-level=high`; no test or build package in the production tree | Passed; the full audit reports 11 moderate advisories in development dependencies (see [known risks](#known-risks)) |
| Frontend | Type check, ESLint (`--max-warnings 0`), Vitest, production build | Passed: 27 test files, 745 tests after the audit's fix (744 before). One full run while the fuzzing campaign loaded every core had two profile tests exceed their time limit; both passed alone and in the full rerun without that load (see [known risks](#known-risks)) |
| End-to-end | `scripts/e2e.sh` against `bin/modbusly` (built with the embedded interface) and PyModbus, Chromium and Firefox | Passed: 134 tests, before and again after the audit's fix |
| Builds | `scripts/cross-build.sh`: six targets with `CGO_ENABLED=0`, `-tags embedui`, `-trimpath`, checked with `go version -m` | Passed |
| Builds | Smoke test (`TestSmoke_*`) against `bin/modbusly` (before and after the fix) and against the cross-built linux/amd64 binary | Passed |
| Release | `goreleaser check`; snapshot build; `sha256sum -c checksums.txt`; `release_test.go` (tag `release`) on the archives | Passed: six archives, every checksum verified, `TestRelease_*` passed; `scripts/release-image.sh` built linux/amd64 and linux/arm64 with binaries equal to the archives (nothing pushed) |
| Docker | `docker build --check` and `docker compose config` for the production image and both test servers | Passed: no warnings |
| Container image | `scripts/podman-smoke.sh` (production image against PyModbus) | Passed: all checks of the script (the script was run with Docker before the switch to Podman, see [`podman.md`](podman.md#verification)) |
| Licenses | `scripts/third-party-notices.sh` | Passed |
| Documentation | `scripts/check-docs.sh` | Passed |
| Scripts and CI | shellcheck 0.11.0 on `scripts/*.sh`; actionlint 1.7.12 (with shellcheck) on both workflows | Passed |
| UX | Walkthrough of connect, read, write, diagnose, save profile and monitor in Chromium at 1280 px (light) and 320 px (dark), screenshots inspected | Every step completed, no console errors; one defect found and fixed (below) |

## Checks not executed

- **GitHub Actions**: neither workflow's results could be inspected here. No run of the release workflow is recorded, so its six-runner smoke test, the GHCR push and the draft release are unverified.
- **Windows and macOS**: no test, interoperability run, end-to-end test or binary start on these systems in this audit. CI is configured to run the Go tests and the smoke test on windows/amd64 and macOS arm64.
- **arm64**: linux/arm64, windows/arm64 and darwin/amd64 binaries were built and inspected, never started.
- **Real devices**: no physical Modbus device or gateway; only PyModbus, libmodbus and test servers written in this repository.
- **Manual accessibility and usability**: no screen reader pass (A4) and no moderated usability test (L1, L4, S7, E5). Automated tests and the walkthrough above are not a substitute for testing with users.

## Protocol correctness

The compliance matrix was walked row by row against the code. All public function codes the *MODBUS Application Protocol Specification V1.1b3* defines for Modbus TCP are implemented in the client with the limits of APP §6 (for example 2000 bits, 125 registers, 1968 coils and 123 registers written, 121 written and 125 read for 0x17, 31 FIFO registers, 35 and 27 file sub-requests), and every exception code of APP §7 is decoded and mapped to a write outcome. The serial-line-only function codes (0x07, 0x08, 0x0B, 0x0C, 0x11), reserved and user-defined codes can only be sent through the bounded raw request; the CANopen General Reference (0x2B / 0x0D) is supported in its framing only.

Reachable from the binary today: 0x01–0x06, 0x0F, 0x10 and 0x2B / 0x0E. The client methods for 0x14–0x18 and the raw request have no HTTP endpoint or UI yet.

Interoperability, as executed in this audit:

| Function codes | PyModbus 3.16.1 | libmodbus 3.2.0 |
| --- | --- | --- |
| 0x01–0x04 reads | Passed: values, quantities 1 to maximum, addresses 0 and 65535, exception 02 | Passed: the same |
| 0x05, 0x06, 0x0F, 0x10 writes | Passed: acknowledgement, read-back on a second connection, neighbours unchanged, exception 02 without partial write | Passed: the same |
| 0x16, 0x17 | Passed; PyModbus writes before it checks the 0x17 read range (recorded deviation) | Passed; checks both ranges before writing |
| 0x14, 0x15, 0x18 | Framing only: PyModbus stores no file records or FIFO queues | Not implemented by libmodbus: exception 01 decoded |
| 0x2B / 0x0E | Passed: streams in one and three transactions, individual access, exceptions 02 and 03 | Not implemented by libmodbus: exception 01 decoded |
| 0x2B / 0x0D and reserved MEI types (raw request) | Exception 01 decoded | Exception 01 decoded |
| Unsupported function code, unit without device, read-only data | Passed | Passed |

No independent server stores file records or FIFO queues, so their data semantics are tested only against the in-process server.

## Application correctness

Reviewed in the code: the TCP connection lifecycle and its states, context cancellation (a queued request is never sent after cancellation; a sent one stays outstanding until its answer or timeout), timeouts on every dial, write and frame, one outstanding transaction per connection, discarded late responses, write outcome classification and request-identifier idempotency, session ownership and expiry, Host, Origin and `Sec-Fetch-Site` checks, constant-time token comparison, body and header limits, HTTP server timeouts, and the cleanup of connections when a session ends or Modbusly stops. The race detector run above covers the concurrent paths the tests exercise. No defect was found.

## Defects found and corrected

- Web interface: in a connection's *Diagnostics* view the sidebar no longer marked the connection as the current page, neither visually nor with `aria-current`, so the user's location was lost there. Fixed in `connection-nav.tsx`, with a component test that failed before the fix.
- `docs/architecture.md` called the design "mostly planned" and did not list what had been built; `internal/values`, scans and Server-Sent Events read as built. Status, list and planned markers corrected.
- `docs/compliance.md`: the polling reconnect was listed under *implemented* although polling stops on a connection loss; APP §4.4 still said writing in the UI "follows". Corrected.
- `docs/ux/acceptance-criteria.md`: a broken sentence in the status of A1. Corrected.

## Unsupported or incomplete features

- Not reachable over HTTP or in the UI: Mask Write Register, Read/Write Multiple Registers, file records, FIFO queue, raw requests.
- Not implemented: data types and word order (only unsigned 16-bit registers), reads larger than one request, the write journal and an automatic read-back in the UI, a live traffic log, statistics, scans, the event stream, history export, profile import and export, a keyboard shortcut for *Read again*.
- Partial protocol coverage (compliance matrix §12): TCP §4.2.1 (one ADU per segment asserted only as one write call), TCP §4.2.2 (idle half-open detection by keep-alive not exercised), TCP §4.4.1 (unmatched responses are counted, not logged), CANopen General Reference (framing only).
- UX criteria not verified: L1, L4, S7, E5 (usability tests), A4 (screen readers), E3 (no command palette), F2 (error table per row), parts of S4, E1, A2, A3 and F1.

## Known risks

- **Unverified platforms and CI.** Runtime behaviour on Windows, macOS and arm64, the GitHub Actions results and the release workflow are not verified by this audit (see [checks not executed](#checks-not-executed)).
- **Development dependency advisory.** `npm audit` reports a moderate denial-of-service advisory in `minimatch` 10.2.6 (GHSA-g3hv-75wg-m249, fixed in 11.0.1), pulled in by ESLint and typescript-eslint, which require `^10`. It affects only linting of the repository's own files, never the built interface or the binary; CI's `npm audit --audit-level=high` and the production audit pass. Waiting for an ESLint toolchain that accepts a fixed version. Resolved on 2026-12-11 (after this audit): ESLint 10.16.0 and typescript-eslint 8.75.0 accept `minimatch` 11, which the lockfile now resolves to 11.0.12; `cross-spawn`, also a development dependency of ESLint, moved to 7.1.2 for its Windows injection advisories, and `npm audit` reports nothing.
- ***Responding* stays after the device stops answering.** The connection header shows *Responding* from the first valid response until the connection state changes; a device that answered once and then times out still shows *Responding*, while each failed read reports the timeout. This matches the specified criterion S8 but can mislead during diagnosis.
- **Timing-sensitive component tests.** Under heavy CPU load, two tests of the profile editor exceeded Vitest's 5 s limit once. CI runners are not loaded like that, but a flaky run there would look like a regression.
- **No independent data check for file records and FIFO queues**, no real devices or gateways, no usability or screen reader tests (above).
- **Unencrypted HTTP when exposed.** With `--allow-remote` or the container image published on a reachable address, the token, session and device data travel unencrypted; documented, with TLS reverse proxy or SSH tunnel as the remedy.

## Remaining work

Follow-up work:

- *Responding* that reflects the latest transaction, for example *No response to the last request* after a timeout (UX and client change).
- Update the ESLint toolchain once it accepts `minimatch` 11, or an override once compatible.
- Make the slow profile editor tests robust against loaded machines (longer per-test limit or fewer user-event steps).
- First runs of CI and the release workflow on GitHub, with their results recorded in the compliance matrix (a maintainer step; the matrix counts no row as verified before).
- Open roadmap items: runtime verification on Windows and macOS, accessibility audit with screen readers, moderated usability tests, the advanced function codes and raw requests over HTTP and in the UI, errors and recovery per error table row, the event stream and live traffic log, data types, scans, profile import and export, security and compliance review completion, user guide and changelog.

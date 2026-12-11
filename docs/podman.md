# Running Modbusly with Podman

**Status: developer preview.** The repository contains a production [`Containerfile`](../Containerfile) and a [`compose.yaml`](../compose.yaml) example. Releases publish the image, or build it from a checkout. The [release workflow](releasing.md) publishes it for each release as `ghcr.io/emanuel-sonnek/modbusly:<version>` for linux/amd64 and linux/arm64 (also `MAJOR.MINOR` and `latest` for versions that are not pre-releases), after checking that its binaries equal those of the Linux release archives.

Modbusly uses [Podman](https://podman.io) to build and run containers ([ADR 0006](adr/0006-podman-as-the-container-tool.md)): it is open source, costs no license fee and runs on Linux, Windows and macOS. The image is a standard container image, so other OCI-compatible runtimes can run it too; this guide describes Podman only.

The container serves the complete web interface and its API, and connects to any Modbus TCP device it can reach over the network. It needs no host networking and no privileges, and it runs rootless.

## Install Podman

| Platform | Install |
| --- | --- |
| Linux | The distribution's `podman` package, for example `sudo apt install podman` or `sudo dnf install podman`. Podman 4.9 or later |
| Windows, macOS | Podman from [podman.io](https://podman.io/docs/installation) (optionally Podman Desktop), then `podman machine init` and `podman machine start`. Containers run in a Linux virtual machine |

For the Compose example, install `podman-compose` 1.6 or later, for example with `pipx install podman-compose`. `podman compose` runs it; if Docker Compose is also installed, select the provider with `PODMAN_COMPOSE_PROVIDER=podman-compose`. Older versions such as 1.0.6 (the Ubuntu 24.04 package) silently ignore the process limit of the example.

## What the image contains

| Stage | Base (pinned by digest) | Produces |
| --- | --- | --- |
| `frontend` | `docker.io/library/node:24.22.1-trixie-slim` | The web interface: `npm ci` with the committed lockfile, `npm run build` |
| `backend` | `docker.io/library/golang:1.27.5-trixie` | `/modbusly`: a static binary, `CGO_ENABLED=0`, `-tags embedui` (frontend embedded), `-trimpath`, version stamped from the `VERSION` build argument; `/licenses`: Modbusly's `LICENSE` and `THIRD_PARTY_NOTICES.md` ([`scripts/third-party-notices.sh`](../scripts/third-party-notices.sh)) |
| runtime | `gcr.io/distroless/static-debian13:nonroot` | The binary, `/licenses`, an empty `/data` directory owned by the runtime user, CA certificates, time zone data and `/etc/passwd`; nothing else |

Image references are fully qualified, because Podman resolves short names such as `golang` only when the host configures search registries. The runtime image has no shell, no package manager, no Node.js, no Python and no libmodbus (PyModbus and libmodbus are used only by the test servers). It runs as user and group `65532` (`nonroot`). Its size is about 19 MB.

Image defaults:

| Setting | Value | Meaning |
| --- | --- | --- |
| `ENTRYPOINT` | `["/modbusly"]` | |
| `CMD` | `["--allow-remote"]` | Allows the non-loopback listener below. Replacing the command removes it, and Modbusly then refuses to start rather than listen on the network without it |
| `MODBUSLY_LISTEN` | `0.0.0.0:7502` | Listen on every interface *of the container*. What reaches it from outside is decided by the port you publish |
| `MODBUSLY_CONFIG_DIR` | `/data` | Devices are saved in `/data/devices.json` |
| `USER` | `65532:65532` | Non-root |
| `EXPOSE` | `7502/tcp` | Documentation only; `EXPOSE` publishes nothing |
| `HEALTHCHECK` | `/modbusly healthcheck` every 30 s, after a start period of 30 s | Sends `HEAD /` to the address in `MODBUSLY_LISTEN` and needs `200 OK` within 3 s |

## Build

```sh
podman build --format docker -t modbusly .
podman build --format docker --build-arg VERSION=v0.1.0 -t modbusly:v0.1.0 .   # stamp a version
```

`--format docker` keeps the health check: the default OCI image format has none, and Podman drops `HEALTHCHECK` with a warning. `VERSION` may contain letters, digits and `. _ + -`; anything else fails the build. The frontend and the binary are built on the build machine's platform and the binary is cross-compiled, so a build for another platform (`--platform linux/arm64`) needs no emulation. The release workflow builds both platforms the same way and pushes them as one manifest list ([releasing](releasing.md)).

## Run

```sh
podman run -d --name modbusly \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  -p 127.0.0.1:7502:7502 \
  -v modbusly-data:/data \
  modbusly
podman logs modbusly     # prints the launch address with its token
```

Run these commands as your normal user (rootless Podman); no `sudo` is needed. Open the address from the log, `http://127.0.0.1:7502/session?token=…`, in a browser on the same machine. With `podman machine` on Windows and macOS, Podman forwards the published port to the host, so the same address works there. The token changes on every start. To keep one across restarts, generate a random token of at least 32 characters and pass it through the environment, so that it does not appear on the command line:

```sh
export MODBUSLY_TOKEN="$(openssl rand -base64 32)"
podman run -d --name modbusly -e MODBUSLY_TOKEN ... modbusly
```

The log then shows `token=<your token>` instead of the token. The web interface always shows the *Exposed on the network* warning in a container, because Modbusly listens on `0.0.0.0` there and cannot see which port Podman publishes.

The flags `--read-only`, `--cap-drop ALL` and `no-new-privileges` are optional but recommended: Modbusly writes only to `/data` and needs no capability, not even to bind its port (7502 is not a privileged port).

### Podman Compose

```sh
BUILDAH_FORMAT=docker podman compose up -d --build
podman compose logs modbusly
podman compose down            # then podman volume rm modbusly_modbusly-data to delete the saved devices
```

`BUILDAH_FORMAT=docker` does for the Compose build what `--format docker` does for `podman build`. The example [`compose.yaml`](../compose.yaml) publishes the port on `127.0.0.1` only, keeps devices in the named volume `modbusly-data`, runs with a read-only file system, no capabilities, `no-new-privileges` and memory and process limits, and takes `MODBUSLY_TOKEN` and `MODBUSLY_ALLOWED_HOSTS` from the environment or an `.env` file next to it. Compose runs the service on its own network (`modbusly_default`).

## Configuration

Every setting is a command-line flag; most also have an environment variable, which is easier to set for a container. A flag given on the command line takes precedence over its variable.

| Variable | Flag | Default in the image | Meaning |
| --- | --- | --- | --- |
| `MODBUSLY_LISTEN` | `--listen` | `0.0.0.0:7502` | Address and port inside the container. Without `--allow-remote` only loopback addresses are accepted |
| — | `--allow-remote` | given by `CMD` | Allows a non-loopback listen address. Deliberately has no environment variable: serving on the network always needs the flag |
| `MODBUSLY_TOKEN` | `--token` | random per start | Launch token, at least 32 characters |
| `MODBUSLY_ALLOWED_HOSTS` | `--allowed-host` (repeatable) | none | Comma-separated host names or IP addresses, with or without `:port`, that the browser may use in addition to `127.0.0.1`, `localhost` and `[::1]` with the listen port. Entries from both are combined |
| `MODBUSLY_CONFIG_DIR` | `--config-dir` | `/data` | Directory of `devices.json` and of the optional `config.json`; its `listen` has no effect in the image, whose `MODBUSLY_LISTEN` takes precedence ([configuration file](installation.md#configuration-file)) |

Wrong values stop the container at startup with exit code 2 and a message naming the variable, for example `MODBUSLY_LISTEN: invalid --listen address "0.0.0.0": address 0.0.0.0: missing port in address`.

**Host port and container port must match.** The browser sends the address it opened in the `Host` header, and Modbusly accepts only names with its own port, as a defence against DNS rebinding. With `-p 127.0.0.1:8080:7502`, every request would be refused with `421 host_not_allowed`. To use another port, change both:

```sh
podman run ... -e MODBUSLY_LISTEN=0.0.0.0:8080 -p 127.0.0.1:8080:8080 modbusly
```

Alternatively keep the container port and allow the published address explicitly, for example `-e MODBUSLY_ALLOWED_HOSTS=127.0.0.1:8080,localhost:8080`.

To pass more flags, repeat `--allow-remote`, because the arguments replace the image's command:

```sh
podman run ... modbusly --allow-remote --allowed-host modbusly.example
```

## Network scenarios

| Scenario | What to do |
| --- | --- |
| Browser on the same machine | Publish on loopback: `-p 127.0.0.1:7502:7502` (the default of the examples) |
| Modbus device on the LAN or another network | Nothing: the container reaches every address the host can route to, through Podman's outbound NAT. Enter the device's IP address or host name |
| Modbus server in another container | Put both on one user-defined network (`podman network create`) and use the service or container name as host, for example `plc-sim` and port 502 |
| Modbus server on the host | Use `host.containers.internal` as host. Podman adds the name to every container; under `podman machine` its DNS resolves it. See the notes below |
| Browser on another machine | Only deliberately, see [access from other machines](#access-from-other-machines) |

Host networking (`--network host`) is neither needed nor recommended: it removes the container's network boundary and publishes Modbusly on every interface of the host.

Notes on reaching the host:

- `host.containers.internal` resolves to an address of the host that the container can reach; which one depends on the Podman version, rootless or rootful mode and the network. A service that listens only on the host's `127.0.0.1` may not be reachable through it; let it listen on the host's network address or on all interfaces.
- Rootful Podman forwards published ports with its own firewall rules (netavark), which can bypass `ufw` or `firewalld`. Rootless Podman publishes ports through a user-space process on the host, so the host firewall applies to it like to any other program. Connections from a container to a native Modbus server on the host may need a firewall rule that allows the container network to reach the server's port.

### Access from other machines

Publishing the web interface beyond the host is never the default. It needs two explicit changes:

1. Publish the port on a reachable address, preferably one specific address: `-p 192.168.1.20:7502:7502`. (`-p 7502:7502` without an address publishes on every interface of the host.)
2. Allow the address the other machines use: `-e MODBUSLY_ALLOWED_HOSTS=192.168.1.20:7502`. Without it, Modbusly answers `421 host_not_allowed`.

Every user then still needs the launch token. Read the risks below first; prefer an SSH tunnel (`ssh -L 7502:127.0.0.1:7502 podman-host`, keeping the loopback publication) or a reverse proxy that terminates TLS and adds its own authentication, with the proxy's public name in `MODBUSLY_ALLOWED_HOSTS`.

## Security

Modbus TCP has no authentication. Whoever controls Modbusly can read every device it can reach and, after enabling write mode on a connection, write to coils and registers. Exposing the web interface exposes that ability.

What always applies, also in a container:

- The API needs a session, which only the launch token creates; there is no unauthenticated access to reads or writes. Writes additionally need write mode enabled on the connection, a matching `Origin` header and a request identifier, and are sent once and never retried ([security design](security.md)).
- The image publishes nothing by itself. The examples publish on `127.0.0.1`, and requests for host names other than the loopback names and the configured ones are refused (DNS rebinding).
- Modbusly logs a warning naming the addresses it listens on, and the web interface shows a permanent *Exposed on the network* banner.
- Rootless Podman runs the container without root privileges on the host: even a compromised container process has at most the rights of your user account, and inside the container it runs as the unprivileged user 65532.

Risks of exposing the web interface to other machines:

| Risk | Consequence | Mitigation |
| --- | --- | --- |
| No encryption | The launch token, the session cookie and all device data cross the network in clear text; anyone who can observe the traffic can take over the session and write to devices | Use an SSH tunnel or a TLS reverse proxy; expose only on trusted networks |
| The token is the only credential | Anyone who obtains it, from a shared link, a screenshot, shell history, `podman inspect` (environment variables) or the container log (a generated token is printed there), has full control, including writes | Generate a long random token, pass it through the environment or an `.env` file readable only by you, run rootless so that only your account can inspect the container (with rootful Podman, everyone with `sudo`), and restart with a new token after it leaked |
| No rate limiting | Tokens can be guessed without delay | The generated token has 256 bits; a token you set must be random and at least 32 characters |
| Published ports may bypass host firewalls | With rootful Podman, a port published on a host address can be reachable even when `ufw` or `firewalld` would block it | Run rootless, publish on `127.0.0.1` or one specific address, or filter on the network |
| Sessions are not per user | All users share one token; Modbusly cannot tell them apart, and at most 8 sessions exist (a new one ends the least recently used) | Treat Modbusly as a single-user tool; run separate instances for separate users |
| Devices behind Modbusly | A device reachable only from the host becomes reachable for whoever can use the web interface | Limit the container's outbound network if needed (Podman networks, firewall rules) |

## Health check, logs and shutdown

- `podman ps` shows the health state. Podman schedules health checks with systemd timers; on a host without systemd (some containers and WSL setups) the state stays `starting`, and `podman healthcheck run modbusly` runs the check on demand (exit code 0 when healthy). `/modbusly healthcheck` reads `MODBUSLY_LISTEN` like the server; if you change the address with `--listen` on the command line instead of the variable, pass the same `--listen` to the health check or set the variable.
- Logs go to standard error (`podman logs`): startup, the exposure warning, sessions, refused requests, connections and every write with its outcome. Tokens and cookies are never logged, except the generated launch token in the startup banner, which is how you receive it.
- `podman stop` sends `SIGTERM`. Modbusly closes all Modbus connections, finishes open HTTP requests within 5 s and exits with code 0. Devices survive; sessions, connections and histories are kept in memory and end with the process.

## Saved data

Devices are the only data Modbusly writes: `/data/devices.json`, mode `0600`, owned by user 65532, only when you save a device ([devices](devices.md)). Mount a named volume on `/data` to keep them; a new named volume takes its owner from the image. A bind mount must be writable by UID 65532 inside the container. With rootless Podman, prepare the directory with `podman unshare chown 65532:65532 ./modbusly-data`, which maps the UID into your user namespace. Without a volume, devices are lost with the container; with `--read-only` and no volume, saving answers `503 devices_unavailable` and everything else works.

## Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| `421` / *this server does not serve the requested host name* | The address in the browser is not `127.0.0.1`, `localhost` or `[::1]` with the listen port. Use matching ports or add the address to `MODBUSLY_ALLOWED_HOSTS` |
| `403` on `/session` | Wrong or old token; take the address from the current `podman logs` |
| Exit code 2: *serving on the network needs --allow-remote* | A command was passed to the image, which replaced `--allow-remote`. Add it to your arguments |
| Build warns *HEALTHCHECK is not supported for OCI image format* | Build with `--format docker` (or `BUILDAH_FORMAT=docker` for Compose) |
| Connection to a device on the host times out | See [notes on reaching the host](#network-scenarios): listen address of the service, host firewall |
| Health state stays `starting` | No systemd on the host; run `podman healthcheck run modbusly` |
| Container `unhealthy` | `podman inspect --format '{{json .State.Health}}' modbusly` shows the health check's output |
| Saving a device fails with `503 devices_unavailable` | `/data` is not writable: mount a volume, or fix the owner of a bind mount with `podman unshare chown` |

## Verification

[`scripts/podman-smoke.sh`](../scripts/podman-smoke.sh) builds the image and checks it end to end; CI runs it in the `containers` job ([testing](testing.md#continuous-integration)). It checks:

- The image configuration (user, the single exposed port, entrypoint, command, health check, environment) and contents: no shell, Node.js, Python, libmodbus or package manager; the binary built with `CGO_ENABLED=0`, `-tags embedui` and `-trimpath`; `modbusly version` reports the embedded web interface.
- Refused configurations: a replaced command without `--allow-remote`, an invalid `MODBUSLY_LISTEN`, a short token and an invalid `MODBUSLY_ALLOWED_HOSTS` each exit with code 2.
- With the container started read-only, without capabilities and with `no-new-privileges`, on a user-defined network and published on `127.0.0.1`: the health check passes; the process runs as `nonroot` (UID 65532); the log warns about exposure and does not contain a token that was set; the port is not reachable on the host's LAN address.
- Through the published port, with the Go test [`cmd/modbusly/podman_test.go`](../cmd/modbusly/podman_test.go): the web interface and every file it loads, the security headers, the Host check, the session (401 without, 403 for a wrong token), and through Modbusly: reads from PyModbus by its name on an internal network without outside access, a write refused in read-only mode and confirmed after enabling write mode, a device saved, and reads from a second PyModbus server through `host.containers.internal` (when that name resolves to an address of the machine) and through the host's LAN address.
- `podman stop` with open Modbus connections: exit code 0 within 5 s and *Modbusly stopped* in the log; after a restart the device is still in `/data/devices.json`.
- Web interface access over the host's LAN address: `421` without `MODBUSLY_ALLOWED_HOSTS`; with it `200`, `401` for the API without a session and `303` for the login.

Where it ran: Linux amd64 (Ubuntu 24.04 in a sandboxed container, Podman 4.9.3 as root), by hand. Every check passed except the `host.containers.internal` read, which the script skipped because the name resolved to the gateway of Podman's default network, not to an address of that machine. The Compose example was started there with podman-compose 1.6.0 and its limits checked with `podman inspect`. Rootless Podman and `podman machine` on Windows and macOS are untested. The `linux/arm64` image is not built with Podman yet. "LAN" means the host's own LAN address; a separate machine on the LAN was not part of the test.

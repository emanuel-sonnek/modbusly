# Security policy

## Reporting a vulnerability

Please do not report security vulnerabilities through public issues, pull requests or discussions.

Report them privately through GitHub instead: open the [Security tab](https://github.com/emanuel-sonnek/modbusly/security) of this repository and choose **Report a vulnerability**. Only the maintainer can see the report.

Please include:

- the Modbusly version (or commit) and your operating system,
- how Modbusly was started (command line flags, environment variables, container or not),
- the steps to reproduce the problem and what an attacker gains,
- a proof of concept, if you have one.

Modbusly is maintained by one person. Reports are acknowledged and handled as soon as possible; please give the maintainer reasonable time to publish a fix before you disclose the issue.

## Supported versions

Fixes are made on `main` and shipped with the next release. Only the latest release receives security fixes.

## Scope

Modbus itself has no authentication: anyone who can reach a device's port 502 can read and write it. Modbusly is not a security boundary for devices; its job is to avoid becoming an _additional_ way to reach them. What Modbusly protects against, and how, is described in the [security design](docs/security.md).

In scope, for example:

- a web page, another local user or a network peer that can read from or write to a device through Modbusly without the launch token or session,
- a write that is sent without the user's confirmation, sent more than once, or reported with a wrong outcome,
- a malformed Modbus response that crashes Modbusly or makes it use unbounded resources,
- weaknesses in the release process, such as artefacts that do not match the source.

Out of scope:

- weaknesses of the Modbus protocol or of devices themselves,
- attacks that require the launch token, or access to the user's account or machine,
- unencrypted traffic when Modbusly is deliberately exposed on the network with `--allow-remote` (documented in [security design](docs/security.md) and [Podman](docs/podman.md)).

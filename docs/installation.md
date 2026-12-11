# Installing Modbusly

Modbusly is a single executable with its web interface built in. It needs no installer, no runtime such as Node.js or Java, and no administrator rights. Starting it opens a local web server on `127.0.0.1:7502` and opens it in your browser.

## Supported platforms

| Operating system | Architectures | Minimum version | Archive |
| --- | --- | --- | --- |
| Linux | amd64 (x86-64), arm64 (AArch64) | Kernel 3.2; any distribution, no C library needed (static binary) | `modbusly_<version>_linux_<arch>.tar.gz` |
| Windows | amd64 (x64), arm64 | Windows 10 or Windows Server 2016 | `modbusly_<version>_windows_<arch>.zip` |
| macOS | amd64 (Intel), arm64 (Apple silicon) | macOS 13 Ventura | `modbusly_<version>_darwin_<arch>.tar.gz` |

The minimum versions are those of Go 1.27, which builds Modbusly ([Go minimum requirements](https://go.dev/wiki/MinimumRequirements)). The web interface is tested in Chromium and Firefox on Linux; other browsers are untested.

Which binaries have run, and where, as recorded in this repository:

| Target | Built and checked | Started |
| --- | --- | --- |
| linux/amd64 | Yes | Yes: on Linux Mint 22.3 (smoke test, end-to-end tests, container image) |
| windows/amd64, windows/arm64, darwin/arm64, darwin/amd64, linux/arm64 | Yes | On GitHub-hosted runners of each platform, in a dry run of the release workflow (2026-12-11): smoke test and Go tests passed. No recorded run on a user's machine |

"Built and checked" means the binary was cross-compiled and its build settings and embedded web interface were checked; it does not show that it runs on that system. The CI workflow starts the windows/amd64 and darwin/arm64 binaries (its results are on the repository's Actions page, not recorded here), and the release workflow starts every one of the six on a GitHub-hosted runner of its platform and makes a Modbus read through it before a release is drafted ([releasing](releasing.md#what-the-workflow-checks)). The binaries of every release, from 0.1.0 on, have passed that check on all six platforms.

## Install with a package manager

The simplest way: one command installs Modbusly, the package manager updates it, and it starts without a security warning. Windows SmartScreen and macOS Gatekeeper check programs that a browser downloaded and marked as coming from the internet; Homebrew and Scoop download the release archives themselves and do not set that mark. They install the same archives as the [releases page](https://github.com/emanuel-sonnek/modbusly/releases) and check them against the SHA-256 checksums of the release. Available from version 0.1.0 on; installing through them has not yet been tried on a user's machine.

macOS and Linux, with [Homebrew](https://brew.sh):

```sh
brew install emanuel-sonnek/tap/modbusly
modbusly
```

Windows, with [Scoop](https://scoop.sh), in PowerShell:

```powershell
scoop bucket add modbusly https://github.com/emanuel-sonnek/scoop-bucket
scoop install modbusly
modbusly
```

Scoop also adds _Modbusly_ to the Start menu (folder _Scoop Apps_), which opens it in a console window like a double-click on `modbusly.exe`. The package for the Windows Package Manager, `winget install EmanuelSonnek.Modbusly`, will be available once Microsoft has accepted it.

If Smart App Control is turned on in Windows 11 (_Windows Security → App & browser control_), it blocks unsigned programs however they were installed, so Modbusly does not start there ([unsigned binaries](#unsigned-binaries)); the [container image](#container-image) is not affected.

The tap ([`emanuel-sonnek/homebrew-tap`](https://github.com/emanuel-sonnek/homebrew-tap)) and the bucket ([`emanuel-sonnek/scoop-bucket`](https://github.com/emanuel-sonnek/scoop-bucket)) are updated by the release process of this repository ([releasing](releasing.md#package-managers)).

## Download

Without a package manager, open the [releases page](https://github.com/emanuel-sonnek/modbusly/releases) and download, from the latest release:

- the archive for your system and architecture (table above), and
- `checksums.txt`.

To find your architecture: on Linux and macOS run `uname -m` (`x86_64` is amd64, `aarch64` or `arm64` is arm64); on Windows run `$env:PROCESSOR_ARCHITECTURE` in PowerShell (`AMD64` or `ARM64`).

## Verify the download

`checksums.txt` lists the SHA-256 checksum of every archive. Compare it before you start a downloaded program; it detects a damaged or replaced file. Run the command in the folder with both files, with your archive's name:

Linux:

```sh
grep ' modbusly_1.2.3_linux_amd64.tar.gz$' checksums.txt | sha256sum -c
```

macOS:

```sh
grep ' modbusly_1.2.3_darwin_arm64.tar.gz$' checksums.txt | shasum -a 256 -c
```

Both print `modbusly_….tar.gz: OK`; anything else means the file must not be used. Windows (PowerShell):

```powershell
$archive = "modbusly_1.2.3_windows_amd64.zip"
$expected = ((Get-Content checksums.txt | Where-Object { $_.EndsWith(" $archive") }) -split '\s+')[0]
(Get-FileHash -Algorithm SHA256 $archive).Hash.ToLower() -eq $expected   # must print True
```

The checksums come from the same release page as the archives, so they detect damage and a replaced archive, but not a release page that was itself tampered with. The binaries are not signed (see [unsigned binaries](#unsigned-binaries)).

## Install and start

Every archive contains one folder with the executable, `LICENSE`, `README.md` and `THIRD_PARTY_NOTICES.md` (the licenses of the software compiled into Modbusly).

### Linux

```sh
tar -xzf modbusly_1.2.3_linux_amd64.tar.gz
cd modbusly_1.2.3_linux_amd64
./modbusly
```

To start it from anywhere, copy it to a directory on your `PATH`, for example `install -m 0755 modbusly ~/.local/bin/` (just for you) or `sudo install -m 0755 modbusly /usr/local/bin/` (for every user).

### Windows

In PowerShell:

```powershell
Expand-Archive modbusly_1.2.3_windows_amd64.zip -DestinationPath .
cd modbusly_1.2.3_windows_amd64
.\modbusly.exe
```

Double-clicking `modbusly.exe` in Explorer also works: it opens a console window that shows the link and opens Modbusly in your browser, and closing that window stops Modbusly. If Modbusly cannot start, the window stays open with the reason until you press `Enter`.

On the first start, Microsoft Defender SmartScreen may show *Windows protected your PC*, because the program is not code-signed ([unsigned binaries](#unsigned-binaries)). If you verified the checksum, choose *More info* and *Run anyway*. By default Modbusly accepts connections only from this computer (`127.0.0.1`); if Windows Firewall asks whether to allow incoming connections, you can refuse.

### macOS

```sh
tar -xzf modbusly_1.2.3_darwin_arm64.tar.gz
cd modbusly_1.2.3_darwin_arm64
./modbusly
```

Modbusly is not notarized by Apple. When the archive was downloaded with a browser, macOS marks it as downloaded from the internet (quarantine), and Gatekeeper refuses to start the program with a message that Apple could not verify it. If you verified the checksum, remove the mark before you start it:

```sh
xattr -d com.apple.quarantine modbusly   # "No such xattr" means it was not marked
```

Alternatively, try to start it once, then open *System Settings → Privacy & Security* and choose *Open Anyway* next to the message about `modbusly`. On Apple silicon, use the arm64 archive; the amd64 one runs only through Rosetta 2.

## First steps

Modbusly opens your default browser with a link such as `http://127.0.0.1:7502/session?token=…`, which starts a session and shows the start screen, and prints the same link in its window. If the browser does not open, open that link in a browser on the same computer. The link changes on every start. Stop Modbusly with `Ctrl+C` in its window, or by closing the window.

The browser is opened through a temporary start file that only you can read and that Modbusly deletes when it stops, so that the secret token never appears in the list of running programs. It is not opened:

- with `--no-browser` or the environment variable `MODBUSLY_NO_BROWSER` set to any value other than `0` or `false`, for example `MODBUSLY_NO_BROWSER=1`;
- when Modbusly serves the network (`--allow-remote`, and always in the container image);
- on Linux without a graphical session (for example over SSH), or when the default browser is a Snap or Flatpak package (such as Firefox on Ubuntu), which cannot read the start file: open the printed link instead.

If port 7502 is taken by another program and you did not choose an address with `--listen`, `MODBUSLY_LISTEN` or the [configuration file](#configuration-file), Modbusly uses the next free port (up to 7512), warns that it did, and prints the link with it; a bookmark with port 7502 then reaches the other program, not Modbusly. If the program on 7502 answers like Modbusly, Modbusly assumes it is already running and does not start a second time: use the browser tab or the window of the one that runs.

On Windows, if Modbusly was started by a double-click and stops with an error, its window stays open with _Press Enter to close this window_, so that the message can be read.

```sh
modbusly --help                          # all options
modbusly version                         # version, and whether the web interface is embedded
modbusly --listen 127.0.0.1:8080         # a fixed other port
modbusly --no-browser                    # only print the link
```

How to connect, read and write: [using the web interface](../README.md#using-the-web-interface-developer-preview).

Saved devices are kept in `devices.json` in Modbusly's configuration folder: `~/.config/modbusly` on Linux, `~/Library/Application Support/modbusly` on macOS and `%AppData%\modbusly` on Windows ([devices](devices.md)).

## Configuration file

To start Modbusly on another port every time, also from the Start menu or as installed by a package manager, create `config.json` in the configuration folder above (`--config-dir` or `MODBUSLY_CONFIG_DIR` choose another folder):

```json
{"listen": "127.0.0.1:8080"}
```

`listen` is the only setting so far, the address and port Modbusly serves on, as `--listen`. A flag on the command line takes precedence over `MODBUSLY_LISTEN`, which takes precedence over the file. A port set in the file is never replaced by another one: if it is in use, Modbusly does not start. The file can choose loopback addresses only; serving on the network always needs `--allow-remote` on the command line. Modbusly reads the file at every start and never writes it. A file that is not a single JSON object, has an unknown or empty setting or an invalid address stops the start with a message naming the file, so that a mistake is not silently ignored; the startup log names the file when its address is used. `modbusly healthcheck` reads it too.

## Update and uninstall

With Homebrew, update with `brew upgrade modbusly` and uninstall with `brew uninstall modbusly`; with Scoop, `scoop update modbusly` and `scoop uninstall modbusly`. Otherwise, to update, replace the executable with the one from the new release, and to uninstall, delete it. Devices stay where they are in every case; to remove them too, delete the configuration folder above.

## Container image

Releases also publish a container image for linux/amd64 and linux/arm64 to the GitHub Container Registry as `ghcr.io/emanuel-sonnek/modbusly`, tagged with the version (for example `1.2.3`), and for releases that are not pre-releases also with `MAJOR.MINOR` (for example `1.2`) and `latest`. Its binary is byte-for-byte the one in the Linux archive of the same release. How to run it with Podman, and what to consider before making it reachable from other machines: [Podman](podman.md).

## Unsigned binaries

The binaries are neither code-signed for Windows nor notarized for macOS (the macOS arm64 binary carries only the ad-hoc signature the Go linker adds, which Apple silicon requires). That is why Windows and macOS warn on the first start of a downloaded archive. Verify the checksum before you allow the program to run, or install Modbusly with a [package manager](#install-with-a-package-manager), which checks the checksum itself and avoids the warning. Code signing and notarization are not planned.

# Releasing Modbusly

How a release is built, verified and published. Users find the download and installation steps in [installation](installation.md).

**Status:** the release workflow and its configuration exist, were tested locally and ran on GitHub as a dry run (see [verification](#verification)); the first release is 0.1.0.

A release consists of:

| File | Contents |
| --- | --- |
| `modbusly_<version>_linux_amd64.tar.gz`, `…_linux_arm64.tar.gz` | Folder `modbusly_<version>_<os>_<arch>/` with `modbusly`, `LICENSE`, `README.md`, `THIRD_PARTY_NOTICES.md` |
| `modbusly_<version>_darwin_amd64.tar.gz`, `…_darwin_arm64.tar.gz` | The same for macOS |
| `modbusly_<version>_windows_amd64.zip`, `…_windows_arm64.zip` | The same with `modbusly.exe` |
| `checksums.txt` | SHA-256 of the six archives, in the format of `sha256sum` |
| `ghcr.io/emanuel-sonnek/modbusly:<version>` | Container image for linux/amd64 and linux/arm64, whose binaries equal those of the Linux archives |

Every binary is built with `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=false`, `-tags embedui` (the web interface embedded) and `-ldflags "-s -w -X main.version=<version>"`, by the Go toolchain named in `go.mod`, from the standard library only. `THIRD_PARTY_NOTICES.md` holds the licenses of the software compiled into the binary: the Go standard library and runtime, and the npm packages bundled into the web interface (written by [`scripts/third-party-notices.sh`](../scripts/third-party-notices.sh) from the list `npm run build` produces, which is also embedded and served at `/third-party-licenses.md`).

## Versions

Modbusly uses [Semantic Versioning 2.0.0](https://semver.org/spec/v2.0.0.html). A release is a Git tag `vMAJOR.MINOR.PATCH`, optionally with a pre-release such as `v0.2.0-rc.1`; build metadata (`+…`) is refused, because image tags cannot contain `+`. The version inside the binary, the archive names and the image tags drop the `v` (`modbusly version` prints `modbusly 0.2.0-rc.1`).

- While Modbusly is a developer preview, versions stay below 1.0.0, and a minor version may change behaviour.
- A version with a pre-release part becomes a GitHub pre-release and gets only its own image tag; any other version also moves the image tags `MAJOR.MINOR` and `latest`.
- A published version is never rebuilt or replaced. If something is wrong after publishing, release the next patch version.
- Builds outside a release (`scripts/build.sh`) are stamped with `git describe`, for example `v0.1.0-3-g1a2b3c4`; dry runs of the release workflow with the next patch version and `-snapshot`, for example `0.1.1-snapshot`.

## One-time setup

These are repository settings only a maintainer can change:

1. **Protect the `release` environment.** Under *Settings → Environments*, create `release`, add required reviewers, and restrict its deployment to tags matching `v*`. Without it, GitHub creates the environment on the first release without protection, and the publish job runs as soon as the checks pass.
2. **Workflow permissions.** The workflow asks for `contents: write` and `packages: write` in its publish job only; the default token permission can stay read-only.
3. **Image visibility.** After the first image push, check under the account's *Packages* that the `modbusly` package is public; a container package can be private even when its repository is public.
4. **Package managers.** Set up the tap, the bucket and their token as [package managers](#package-managers) describes.

## Making a release

1. **Dry run.** On `main`, start *Actions → Release → Run workflow*. It runs every check below with a snapshot version and publishes nothing. Locally, the build part is:

   ```sh
   (cd web && npm ci && npm run build)
   go install github.com/goreleaser/goreleaser/v2@v2.19.0
   goreleaser check
   goreleaser release --snapshot --clean              # dist/
   MODBUSLY_RELEASE_DIR="$PWD/dist" go test -tags release -run '^TestRelease' ./cmd/modbusly
   VERSION="$(jq -r .version dist/metadata.json)" scripts/release-image.sh   # Podman 4.9 or later
   ```

2. **Update the documentation** for the release: README status, what is new, and anything planned that is now implemented. Commit it to `main`.
3. **Tag and push** (the tag must point to a commit on `main`):

   ```sh
   git tag -a v0.1.0 -m "Modbusly 0.1.0"
   git push origin v0.1.0
   ```

4. **Wait for the checks**, then approve the `release` environment when the publish job asks for it.
5. **Review the draft** under *Releases*: download an archive and `checksums.txt`, verify and start it as [installation](installation.md) describes, and edit the release notes (grouped from the commits since the previous tag).
6. **Publish** the draft. Check the image's visibility (see [one-time setup](#one-time-setup)). Publishing a release that is not a pre-release starts the packages workflow, which updates Homebrew and Scoop ([package managers](#package-managers)).
7. **winget:** submit the winget manifests of the release as [package managers](#package-managers) describes.

If a check fails before publishing, delete the tag (`git push --delete origin v0.1.0`, `git tag -d v0.1.0`) and, if one was created, the draft and the pushed image version, fix the cause on `main` and tag again.

## Package managers

Homebrew (macOS, Linux) and Scoop (Windows) install the release archives without the warnings of SmartScreen and Gatekeeper ([installation](installation.md#install-with-a-package-manager)). Their package descriptions are written by [`scripts/package-manifests.sh`](../scripts/package-manifests.sh) from the release's `checksums.txt`, so they pin the SHA-256 of every archive:

| Package manager | Where the description lives | Updated by |
| --- | --- | --- |
| Homebrew | `Formula/modbusly.rb` in `emanuel-sonnek/homebrew-tap` (a formula, not a cask: Homebrew sets the quarantine mark on casks, which brings back Gatekeeper's warning) | the packages workflow |
| Scoop | `bucket/modbusly.json` in `emanuel-sonnek/scoop-bucket` | the packages workflow |
| winget | `manifests/e/EmanuelSonnek/Modbusly/<version>/` in [`microsoft/winget-pkgs`](https://github.com/microsoft/winget-pkgs) | a maintainer, by pull request; Microsoft reviews and validates it |

The [packages workflow](../.github/workflows/packages.yml) runs when a release that is not a pre-release is published (a draft's download links do not work yet). It checks that the release is published and not a pre-release, writes the descriptions from the tag's version of the script, keeps them for 30 days as the artifact `package-manifests` and commits the formula and the Scoop manifest to the two repositories. Only that last job, in the `packages` environment, holds the token that may push there; it runs neither code of this repository nor a third-party action. To repeat a run, start *Actions → Packages → Run workflow* from the release's tag with that tag as input.

**One-time setup:**

1. Create two public repositories, `homebrew-tap` and `scoop-bucket`, under the same account as this one. The name `homebrew-tap` makes `brew install emanuel-sonnek/tap/modbusly` work.
2. Create a fine-grained personal access token (*Settings → Developer settings → Personal access tokens → Fine-grained tokens*): *Repository access* only these two repositories, *Permissions → Contents: Read and write*, nothing else. Note its expiry date: renew it before then.
3. Under *Settings → Environments* of this repository, create `packages`, restrict its deployment to tags matching `v*`, and add the token as the secret `PACKAGES_TOKEN`.
4. Optional: the repository variables `PACKAGES_GIT_NAME` and `PACKAGES_GIT_EMAIL` set the author of the commits in the two repositories; without them, the commits are made as `github-actions[bot]`.

**winget, for each release:** download the artifact `package-manifests` from the packages run, check its folder `winget/manifests/e/EmanuelSonnek/Modbusly/<version>/` with `winget validate --manifest <folder>` on Windows, and open a pull request to `microsoft/winget-pkgs` that adds the folder at the same path, as the [contribution guide](https://github.com/microsoft/winget-pkgs/blob/master/CONTRIBUTING.md) of that repository describes. Microsoft's validation installs and scans the package; signing is not required, but a new unsigned program may be held for a manual review.

## What the workflow checks

[`.github/workflows/release.yml`](../.github/workflows/release.yml) runs on tags `v*` and on demand. The publish job runs only for a tag and only after every other job passed.

| Job | What it does | Runners |
| --- | --- | --- |
| `ci` | The whole [CI workflow](testing.md#continuous-integration) for the tagged commit (it is called, not repeated) | as in CI |
| `build` | For a tag: that it is `vMAJOR.MINOR.PATCH[-PRERELEASE]` and on `main`. The Go toolchain of `go.mod`, the frontend build, `goreleaser check`, then GoReleaser v2.19.0 ([`.goreleaser.yaml`](../.goreleaser.yaml)) builds the six archives and `checksums.txt` without a token; that GoReleaser's version equals the tag; a second build whose checksums must be identical (file times come from the commit, owners are fixed); then [`cmd/modbusly/release_test.go`](../cmd/modbusly/release_test.go): `checksums.txt` lists exactly the six archives and matches them, each archive holds exactly its four files with fixed modes and owners and no unsafe paths, `LICENSE` and `README.md` equal the repository's, the notices hold the Go license and every bundled package, and each binary has the expected build settings, no module dependency, every file of the frontend build embedded byte for byte, and on darwin/arm64 a code signature; the linux/amd64 binary prints the release version | Linux amd64 |
| `smoke` | Verifies its archive against `checksums.txt` with the commands of [installation](installation.md#verify-the-download) (`sha256sum`, `shasum`, `Get-FileHash`), extracts it as documented, and runs the [smoke test](testing.md#continuous-integration) against the binary: build settings, the version printed, the web interface with its headers, a session and a Modbus read through the API; then `go test ./...` on that platform, in place of CI's `platforms` job, which a release skips, so that a release needs one runner per platform | ubuntu-24.04 (linux/amd64), ubuntu-24.04-arm (linux/arm64), windows-2025 (windows/amd64), windows-11-arm (windows/arm64), macos-15 (darwin/arm64), macos-15-intel (darwin/amd64) |
| `image` | Builds the image for linux/amd64 and linux/arm64 with the [`Containerfile`](../Containerfile) and the runner's Podman, without emulation (only the build stages run, on the runner's platform), and with [`scripts/release-image.sh`](../scripts/release-image.sh) checks that its `/modbusly` equals the binary of the Linux archive for each platform and `/licenses` holds the archive's license files | Linux amd64 |
| `publish` | Tags only, in the `release` environment: creates a draft release with exactly the verified archives and `checksums.txt` (refuses if a release for the tag exists), then logs in to GHCR with `podman login` and the job's token, builds the image again, compares it again, pushes one manifest list (Docker v2 schema 2) under the version tags with `podman manifest push` and checks that both platforms arrived | Linux amd64 |

Security:

- The token is read-only everywhere except in `publish`, which needs `contents: write` (the draft release) and `packages: write` (the image). Nothing that builds code, runs npm or GoReleaser has a write token, and the release workflow uses no secret. The only secret of the release process, `PACKAGES_TOKEN`, belongs to the packages workflow ([package managers](#package-managers)).
- No third-party action: the actions organisation's `checkout`, `setup-go`, `setup-node`, `cache`, `upload-artifact` and `download-artifact` at the commits pinned in CI; GoReleaser built with `go install` (the Go checksum database verifies it); the runner's Podman, which pulls only the base images pinned by digest in the `Containerfile`; the `gh` CLI of the runner.
- GoReleaser cannot publish: `release.disable` is set, and it runs without a token. The draft contains the files the other jobs verified, not a rebuild.
- Tags must be on `main`; a tag elsewhere fails the build job.
- Pushing a tag is the only way to start a publication, and the `release` environment can require an approval before anything is written.

Not part of a release, and not planned: Windows code signing and macOS notarization; the package managers install Modbusly without the warnings they would avoid ([installation](installation.md#unsigned-binaries)). Not part of a release yet: artifact attestations and SBOMs (attestations are free now that the repository is public), a published changelog file, the winget package until Microsoft accepts it ([package managers](#package-managers)).

To update GoReleaser, choose a release, read its changelog, change the version in `release.yml` and in this document, and run the dry run; `goreleaser check` reports deprecated settings.

## Verification

Recorded when the workflow was added, and for its first runs on GitHub.

- GoReleaser v2.19.0 on Linux amd64: `goreleaser check`; snapshot builds and, in a scratch clone with local tags `v0.1.0` and `v0.2.0-rc.1`, tag builds without a token; two consecutive builds produced identical checksums; the release notes are grouped by commit type.
- `release_test.go` passed on the artefacts and failed, as intended, for a wrong checksum, an archive not listed in `checksums.txt`, a directory entry, and a binary built with cgo and without the web interface.
- `scripts/release-image.sh` built both platforms and found their binaries equal to the archives; with `--push` it pushed to a local registry (`registry:3` on `127.0.0.1`) through the pinned BuildKit: `0.1.0`, `0.1` and `latest` for 0.1.0, only `0.2.0-rc.1` for the pre-release, both platforms and the annotations present; the pulled amd64 image printed its version. It failed, as intended, for a changed binary, a version with build metadata and an image name with a tag.
- With Podman (Podman 4.9.3 as on `ubuntu-24.04`, Linux amd64, no emulation): `scripts/release-image.sh` built linux/amd64 and linux/arm64 from a GoReleaser snapshot and found `/modbusly` and `/licenses` of both equal to the archives; with `--push` to a local `registry:2` it pushed a manifest list with both platforms, and the pulled arm64 image carried the health check and the source and revision labels. An image built from other sources than the archives failed the comparison, as intended.
- Started locally: the linux/amd64 binary (smoke test with the version check); the windows/amd64 binary printed its version under Wine 9.0, which is not Windows. The other four binaries are cross-compiled and checked only, until the release workflow starts them.
- On GitHub, *Run workflow* (a dry run, 2026-12-11): every job passed, including the smoke test and `go test ./...` of each release binary on its own platform, all six; `publish` is skipped in a dry run. Two earlier dry runs had failed only because no macOS arm64 runner was available within 15 minutes (*not acquired by Runner*); since then a release needs one macOS arm64 runner instead of two. The packages workflow has not run yet: it needs a published release.

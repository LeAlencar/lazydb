# Prepare package manager manifests

A lazydb release maintainer can generate review copies for a Homebrew tap,
the Arch User Repository (AUR), a Scoop bucket and the WinGet community
repository. This does not reserve package names or imply that any channel
exists. The [standalone downloads](https://github.com/LeAlencar/lazydb/releases)
remain available independently.

## Generate offline

Use the source checkout, a local Go 1.26 or newer toolchain and the **exact
six archives and `sha256sums.txt` intended for the same stable release**.
Use the final bytes from the release build. Repacking an archive can change
its hash. Start with the [release checks](../README.md#development-and-packaging) for the
build, including the target metadata and native smoke test.

For example, replace the illustrative tag below. Run from the checkout root
in a POSIX shell. The output directory must be new and its parent must exist.

```sh
tag=v1.2.3
GOTOOLCHAIN=local GOPROXY=off go run ./scripts/packages \
  -version "$tag" -checksums dist/sha256sums.txt -out "dist/packages-$tag" \
  "dist/lazydb_${tag}_linux_amd64.tar.gz" "dist/lazydb_${tag}_linux_arm64.tar.gz" \
  "dist/lazydb_${tag}_darwin_amd64.tar.gz" "dist/lazydb_${tag}_darwin_arm64.tar.gz" \
  "dist/lazydb_${tag}_windows_amd64.zip" "dist/lazydb_${tag}_windows_arm64.zip"
```

The generator reads only the supplied release files. It does not query
GitHub, execute packaged binaries, run package managers, change taps, submit
packages or trigger workflows. There are no additional module dependencies.
To reproduce the result, run again with a different new destination and use
`diff -ru` on the two trees. Input order and local paths do not affect them.

- The tag must be a canonical `vMAJOR.MINOR.PATCH`. Package versions omit
  the leading `v`. Download URLs keep the tag and point to the named asset
  under `https://github.com/LeAlencar/lazydb/releases/download/`.
- Use the `make dist` checksum format with one SHA-256, two spaces and an
  exact basename per line. Missing, duplicate, extra or mismatched entries,
  including repeated hashes across targets, fail before any output is written.
- Each archive must contain just four regular files at its root, namely
  `LICENSE`, `README.md`, `config.example.json` and executable `lazydb`
  (Windows uses `lazydb.exe`). The binary must contain the matching standalone
  release marker. Older unmarked builds, prereleases and source builds are
  unsupported. Limits match the [updater](update.md) with 2 MiB per document.
- Hashes and markers check consistency. They cannot establish who built a
  binary, prove it runs on a target or confirm that a download URL exists.
  Verify release provenance separately. Before submitting, confirm that
  the public tag serves exactly the reviewed files and hashes.

## Review the four channels

The lazydb maintainer supplies the tag, assets and checksums. Confirm the
current channel owner, package ID and any existing or pending version before
making a submission. Have a second reviewer compare every URL, hash,
architecture, executable path, license and version with the release. Keep
the generated directories separate from live taps and buckets until reviewed.

| Output under the destination | CPU mapping to release archives | Installed command |
| --- | --- | --- |
| `homebrew/Formula/lazydb.rb` | macOS → darwin, Linux → linux. Intel → amd64, ARM → arm64 | Formula `bin/lazydb` linked by Homebrew |
| `aur/lazydb-bin/PKGBUILD` | Linux x86_64 → amd64, aarch64 → arm64 | `/usr/bin/lazydb`, license in `/usr/share/licenses/lazydb-bin/` |
| `scoop/bucket/lazydb.json` | Windows 64bit → amd64, arm64 → arm64 | Scoop shim for root `lazydb.exe` |
| `winget/manifests/l/LeAlencar/lazydb/<version>/` | Windows x64 → amd64, arm64 → arm64 | WinGet portable alias `lazydb` for root `lazydb.exe` |

**Upgrade through the package manager.** These packages reuse the standalone
archives unchanged. The [updater](update.md#supported-installations) can
still check for updates. Windows is check-only and Unix replacement requires
an eligible user-owned standalone file in `~/bin` or `~/.local/bin`. A marker
cannot identify package ownership. Never run `lazydb update --apply` on a
managed copy, even when a custom prefix makes it eligible.

## Manual validation and submission

The steps below are for channel maintainers after review. Some commands
download files or install software. Use disposable native environments for
each supported OS and CPU. After installation, confirm `lazydb --version`
prints the full tag, run `lazydb --demo query 'SELECT 1' --json` and check
that uninstall removes the managed command. Test upgrading a prior package
when one exists. Keep submissions manual and subject to each owner's approval.

### Homebrew

Use a [maintainer-owned tap](https://docs.brew.sh/How-to-Create-and-Maintain-a-Tap)
for this prebuilt [formula](https://docs.brew.sh/Formula-Cookbook), outside
Homebrew/core. Use 64-bit Homebrew on macOS and Linux. Check the Ruby with
`ruby -c Formula/lazydb.rb`, then stage it in a disposable local tap. With
`ref` set to its fully qualified formula name, run `brew audit --strict "$ref"`,
`brew install "$ref"` and `brew test "$ref"`. Review platform support and
macOS signing or quarantine requirements before proposing the formula by PR
to the tap owner.

### AUR

Use an unprivileged Arch build environment with `base-devel` and
[makepkg](https://man.archlinux.org/man/makepkg.8.en). Review the
[PKGBUILD](https://man.archlinux.org/man/PKGBUILD.5.en) before sourcing it.
In `aur/lazydb-bin`, run `bash -n PKGBUILD`, `makepkg --verifysource` and
`makepkg`. Inspect the resulting archive with `pacman -Qlp` before testing
it. Test aarch64 separately on a compatible ARM environment. Arch Linux's
official x86_64 support does not certify that target.

The AUR package maintainer should confirm the `-bin` name, add maintainer
contact information and review `pkgrel` (starts at 1 for a new version).
Regenerate `.SRCINFO` with `makepkg --printsrcinfo > .SRCINFO` after edits.
Follow the [AUR submission guidelines](https://wiki.archlinux.org/title/AUR_submission_guidelines)
to submit just the reviewed PKGBUILD and .SRCINFO via the package's Git repository.

### Scoop

Use PowerShell 7.4+ and Scoop on Windows. From `scoop`, validate the
[app manifest](https://github.com/ScoopInstaller/Scoop/wiki/App-Manifests)
against a local copy of [Scoop's schema](https://github.com/ScoopInstaller/Scoop/blob/master/schema.json)
with `Get-Content -Raw .\bucket\lazydb.json | Test-Json -SchemaFile .\schema.json`.
Require `True`, then test `scoop install .\bucket\lazydb.json` and check that
`Get-Command lazydb` resolves to the expected shim. Submit a PR with the JSON
to the agreed bucket owner. Each version is pinned and requires fresh hashes.

### WinGet

Use WinGet supporting schema 1.28.0. The [three YAML files](https://learn.microsoft.com/en-us/windows/package-manager/package/manifest)
share one ID and version. Review the [ZIP and portable fields](https://github.com/microsoft/winget-pkgs/blob/master/doc/manifest/schema/1.28.0/installer.md).
Run `winget validate --manifest <directory>` on the version directory,
then `winget install --manifest <directory>` in a disposable Windows environment
that permits local manifests. Check the command alias. Confirm the current
[schema and review requirements](https://github.com/microsoft/winget-pkgs/blob/master/.github/PULL_REQUEST_TEMPLATE.md)
and submit the whole version directory in one PR to `microsoft/winget-pkgs`
for community review. Registry acceptance and name availability are independent
of successful generation.

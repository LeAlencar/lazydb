# Update a standalone lazydb release

Run `lazydb update` to check the latest stable GitHub release. A check reads
release metadata only. Startup, help, shell completions, the TUI and MCP
sessions never check or install updates on their own.

```sh
lazydb update
lazydb update --json
```

Review the version and instructions. To install on a supported system, run
the following command explicitly.

```sh
lazydb update --apply
lazydb --version
```

Each invocation checks the latest release again. If a newer release appeared
between commands, `--apply` selects that release. For a specific pinned version,
use a manual installation. An already current copy stays in place. A downgrade
is an error.

## Supported installations

| Installation | How to update |
| --- | --- |
| Standalone Linux or macOS archive, amd64 or arm64 | `--apply` supports a regular file named `lazydb` in `~/bin` or `~/.local/bin`. |
| Standalone Windows archive, amd64 or arm64 | Check with `lazydb update`. Close running copies before replacing `lazydb.exe` manually. |
| Package manager, symlink, shared directory or other path | Use the original package manager or update the standalone file manually. |
| Source, `go install`, development or prerelease build | Repeat the original build or install command. The updater requires a stable archive build. |
| Older release without this command | Install a newer [standalone release](https://github.com/LeAlencar/lazydb/releases/latest) manually first. |

The file and its containing directory must belong to you and permit owner
access. Group or world write access, symbolic links in the path, hard links
and special file mode bits prevent automatic replacement. Always use your
package manager for a managed copy, even if it distributes an unchanged
standalone binary in one of the supported locations. Automatic replacement
is disabled for root and setuid processes.

The installer stages the verified executable in the same directory and
preserves the original permission bits. It checks the original file again
under a nonblocking lock and replaces it with one rename. A failed check,
download, verification or rename leaves the original in place. Close any
other updater before retrying a locked file. A completed update takes effect
at the next launch. Restart long-running sessions when convenient.

## Script output

Use `--json` or pipe stdout for JSON. Use `--format table` to force human
output. For example, a check on Linux might return

```json
{
  "current_version": "v1.9.0",
  "latest_version": "v1.10.0",
  "asset": "lazydb_v1.10.0_linux_amd64.tar.gz",
  "status": "available",
  "next_step": "Run lazydb update --apply to install the latest stable release."
}
```

Exit code 0 covers `current`, `available` and `updated`. Only `updated` means
the file was replaced. Treat `next_step` as guidance for a person. Failures
go to stderr with exit code 1, or 2 for invalid arguments. Discover the
schema offline with `lazydb help update --json`.

## Verification and manual installation

The updater requests the [latest release](https://docs.github.com/en/rest/releases/releases#get-the-latest-release)
of `LeAlencar/lazydb` from `api.github.com`. It accepts a published, stable
`vMAJOR.MINOR.PATCH` tag and the exact archive for the running binary's OS
and architecture. Downloads must use that tag on `github.com` and can redirect
once to `release-assets.githubusercontent.com` over HTTPS.

The metadata request has a 15-second deadline. The entire operation has a
two-minute deadline. Limits are 1 MiB for metadata, 16 KiB for
`sha256sums.txt`, 96 MiB for the archive and 192 MiB for the executable.
Installation verifies the archive's SHA-256 against the six-entry manifest
and checks [GitHub asset digests](https://docs.github.com/en/rest/releases/assets)
for both downloads when supplied. Only the expected regular files are
accepted. The updater checks the executable's Go build information and
release marker without running it, and discards the bundled documentation
and example configuration.

These checks rely on GitHub and the upstream release publisher. A checksum
and binary from the same release cannot independently authenticate the
publisher or protect against a compromised release account. The packaging
marker distinguishes archive builds from ordinary source builds and carries
no signature.

For a manual installation, download the matching archive and
`sha256sums.txt` from the [same release](https://github.com/LeAlencar/lazydb/releases).
Compare the archive's SHA-256 with the exact filename in the manifest using
`sha256sum` on Linux, `shasum -a 256` on macOS or `Get-FileHash -Algorithm SHA256`
in PowerShell. Stop if the hash differs. Extract into a new directory,
inspect the files and replace only the executable you own. Verify the
result with `lazydb --version`.

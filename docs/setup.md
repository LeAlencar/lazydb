# Set up a connection

Run `lazydb setup` in a terminal. Use **↑** and **↓** to choose a source,
then **Enter** to continue. **Shift+Tab** goes back. **Esc** or **Ctrl+C**
cancels without saving. Setup never opens a database or runs a provider.

| Source | What to enter or do |
| --- | --- |
| Demo | Follow the printed commands to try the read-only sample in memory. No profile is needed. |
| SQLite | Enter the path to an existing local file such as `./reports.db`. Setup checks file metadata and saves the absolute path. |
| Environment variable | Enter a variable name such as `ANALYTICS_URL`. Make its value available privately to the process that connects. |
| External secret reference | Enter a public reference to one complete server URL, such as `op://work/app/url`. You can save before installing the provider CLI. |
| OS keyring | Follow the printed [keyring instructions](keyring.md) in a private terminal. Use the hidden prompt of `lazydb connections add work --keyring`. Add `--production` if needed. |

Setup fields are visible. Keep passwords, tokens and database URLs out of
them. Only the dedicated keyring command prompts for a URL. For provider
syntax and private sign-in, see [1Password](1password.md),
[Bitwarden](bitwarden.md) and [Vault](vault.md).

## Review and save

For SQLite, environment variables and references, choose a new public name
such as `analytics`. The wizard uses the [import rules](connections-import.md)
for names and sources. It leaves existing profiles and the active selection
in place. Use `lazydb connections --json` to check saved names.

Review the name, source and setting. Press **p** to switch production
confirmation on or off. With it on, the browser asks before running SQL
editor submissions, including reads. Database permissions still apply.
Only **Ctrl+Y** on the review screen saves the profile. Setup validates
again before replacing the configuration atomically. Avoid editing the
configuration in another process during the save.

Test access separately when you're ready. For a profile called `analytics`,
run the first command and check for `"ok": true` before opening the browser.

```sh
lazydb --conn analytics ping --json
lazydb --conn analytics
```

## Discover options offline

```sh
lazydb setup --json
lazydb setup --format table
lazydb help setup --json
```

An explicit format skips the wizard. A pipe or redirect on either stdin or
stdout defaults to JSON and leaves stdin untouched. Ordinary startup and
MCP never launch setup.

`sources` lists source IDs, labels and example commands. Review examples
before using them. `providers` reports each supported reference `format`,
the provider `executable` and whether it is `available` on `PATH`.
`sign_in` is always `not_checked`. Discovery reads no configuration,
keyring entries or credential values and writes no files.

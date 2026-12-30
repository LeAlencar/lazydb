# Recover a connection without losing your draft

Press **F12** or choose **Reconnect this tab** in **Ctrl+K**. This opens
the same database using the target and SSH route already resolved for the
tab. For [1Password](1password.md), [Bitwarden](bitwarden.md) and
[Vault](vault.md), each attempt reads the current URL or
[mapped fields](1password-fields.md) from the tab's reference. Check the
target after rotation. To pick up updated environment or keyring credentials,
press **c** outside the editor and open the profile in a new tab.

**Check the outcome of a write before trying again.** The server may have
committed a change even if the connection dropped, the query timed out or
you cancelled it. After reconnecting, inspect the affected rows or ask the
database operator to verify the outcome. Reconnecting never submits the
draft, retries a cell edit or resumes a partial result.

## Review a secret connection

When a provider-backed connection fails, the browser offers a guide in
that tab. To open it yourself, press **Ctrl+K**, type `secret` and choose
**Secret connection guide**. Opening the guide is offline. It identifies
the provider by its executable name and displays public profile names
when safe. Keep names free of private data. Use **Up/Down** to scroll
and **Esc** to dismiss the guide without retrying.

| Message | What to check |
| --- | --- |
| Missing provider | The provider executable was not found. Check its installation and the PATH seen by lazydb. |
| Reference unavailable | The provider returned no usable URL or field. Check sign-in, read access, the item and field names, and the value format privately. A failed read alone cannot distinguish these causes. |
| Connection rejected | A structured access denial occurred during connection setup. Verify the database login and permissions. |
| Lookup timed out | Check provider availability. A lookup has up to ten seconds within the overall connection deadline. |
| Connection timed out | Check network reachability, SSH and TLS. |
| Inconclusive failure | No reliable rejection signal was available. Check the route and server before deciding to retry. |
| Saved target changed | Session restore stopped before loading saved drafts. Verify the new target. |

**F12** reads the tab's reference again and reconnects once. Use this
after the value changes or access returns. The guide has no operation
to change a secret or display a provider response. A failed attempt
leaves the drafts offline. Switching tabs while it runs keeps the
response with its original tab.

### When the reference itself changed

Update the saved reference or mapped field names privately. In the guide,
press **Ctrl+R** to review the saved definition offline. Check the
**Reference changed** or **Reference unchanged** status, then press **F12**
to use that definition. **Esc** discards the review. Outside the guide,
**F12** always uses the tab's existing reference.

The review looks up the exact saved profile name, including when the tab
was opened through an alias. It checks the same name again before retrying.
A second edit expires the review. A missing or ambiguous profile, a client
move, or a change to the provider, mapped driver, SSH route, production
flag or required report masks blocks the reload. Restart after changes
outside the reference. A confirmed reference update applies to the
selected tab and future opens of that saved profile. Other open tabs keep
their own references. The guide does not write configuration files.

## While you wait

- Keep typing, switch panes with **Tab**, or use **Ctrl+B** then **n** or
  **p** to [switch tabs](tab-activity.md). Edits made during a run stay in
  the draft. The result belongs to the SQL submitted in the original tab.
- Press **Ctrl+X** to cancel SQL. Finish or cancel a running query before
  reconnecting. Editor queries have a two-minute deadline. An error or
  cancellation clears [partial rows](progressive.md). **F8** can show a
  previous completed result until you reconnect.
- For a slow [table page](table-loading.md), focus the table and press
  **Ctrl+X**. SQL takes priority if both are running. Press **r** in the
  table to retry that page, or in Explorer to refresh the catalog. These
  actions leave editor SQL alone.

## What F12 changes

The tab keeps all [SQL buffers](sql-buffers.md), including file paths,
drafts and carets, plus panel focus, layout and the production guard.
Starting a reconnect clears the old table, navigation trail and result
history. Other tabs keep working. Each attempt waits up to 15 seconds to
connect. Repeated presses while connecting have no effect. **Ctrl+X**
cancels the attempt. If it fails or you cancel, the draft stays available
offline and **F12** starts another attempt.

On success lazydb reloads the catalog. Select a table to read its rows.
To run SQL, review the target and draft, then press **F5** for the whole
draft or **F6** for a [selection or statement](statements.md). Production
tabs ask for **Ctrl+Y** again. Closing the tab discards all its drafts.

## Try the guide without a vault

The following Linux example assumes a local build at `./bin/lazydb`.
Both launches use temporary configuration and a PATH containing only
test files. Neither can reach a database. Exit the first launch with
**Esc**, **q** after checking **Missing provider**.

```sh
(
  set -eu
  unset LAZYDB_DSN
  export XDG_CONFIG_HOME="$(mktemp -d)"
  mkdir -p "$XDG_CONFIG_HOME/lazydb" "$XDG_CONFIG_HOME/fakes"
  cat >"$XDG_CONFIG_HOME/lazydb/config.json" <<'JSON'
{
  "active_conn_index": -1,
  "connections": [
    {"name":"training","secret_ref":"op://example/item/url","production":true}
  ]
}
JSON
  chmod 600 "$XDG_CONFIG_HOME/lazydb/config.json"
  PATH="$XDG_CONFIG_HOME/fakes" ./bin/lazydb --conn training
  printf '%s\n' '#!/bin/sh' 'exit 1' >"$XDG_CONFIG_HOME/fakes/op"
  chmod 700 "$XDG_CONFIG_HOME/fakes/op"
  PATH="$XDG_CONFIG_HOME/fakes" ./bin/lazydb --conn training
)
```

On the second launch, expect **Reference unavailable**. Press **Ctrl+R**
to review the unchanged definition. **F12** retries with the same fake
executable. For the successful rotation, stale review, timeout and draft
isolation scenarios, run the model tests with synthetic providers.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestSecretGuide' -count=1 -v
```

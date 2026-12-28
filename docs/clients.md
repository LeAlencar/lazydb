# Client workspaces

Group saved profiles, [SQL snippets](autocomplete.md#snippets) and
[saved reports](report-templates.md) by name in the optional `clients`
array in `config.json`. Run `lazydb config path` to locate the file.
Grouping is organizational. It grants no permissions and does not restrict
direct access through the CLI, MCP or the database. Use separate credentials
and database roles for access control. Treat names and labels as public
metadata and keep secrets out of them.

Set `"report_theme": "coast.json"` on a client to reuse a local logo,
language and display formats across its profiles. See the
[offline preview with two clients](report-themes.md#preview-two-clients-offline).

## Create a workspace offline

Reserve a name before you have a database. These commands work with a
fresh configuration and leave the active profile unchanged.

```sh
lazydb clients add acme --json
lazydb clients acme --json
```

Creation returns `{"action":"add","name":"acme","profiles":[]}`.
Discovery returns the workspace in the usual list, with empty arrays.

```json
{"clients":[{"name":"acme","profiles":[],"queries":[],"reports":[]}]}
```

To group existing profiles when creating a client, pass each exact name
once. This example saves two environment references without reading their
values or connecting to a database.

```sh
lazydb connections add west-dev --env WEST_DEV_URL
lazydb connections add west-live --env WEST_LIVE_URL --production
lazydb clients add west --profile west-dev --profile west-live --json
lazydb clients west --format table
lazydb help clients add --json
```

The receipt lists names in argument order, here
`{"action":"add","name":"west","profiles":["west-dev","west-live"]}`.
Lazydb checks all references before one save. A duplicate client name,
a missing, ambiguous or invalid profile, or a profile repeated or already
owned by another client leaves the configuration unchanged.

To add a new profile to this workspace, use
`lazydb connections add acme-dev --client acme --env ACME_DEV_URL`.
For a batch, set `client` on each entry in the [import manifest](connections-import.md).
Use **Ctrl+B**, then **s** to browse clients from a tab.

The name `add` also works. Create it with `lazydb clients add add` and
look it up with `lazydb clients add --json`.

## Choose a profile with a short alias

Add an optional `aliases` object to a client. Each key is a local short
name. Its value must exactly match a saved connection listed in that
client's `profiles`.

```json
{
  "name": "acme",
  "profiles": ["acme-warehouse", "acme/finance"],
  "aliases": {"prod": "acme-warehouse", "erp": "acme/finance"}
}
```

```sh
lazydb config check
lazydb clients acme --json
lazydb doctor --ping --conn acme/prod --json
lazydb --conn acme/erp
```

Use `--conn CLIENT/ALIAS` anywhere you would pass a saved profile to
`--conn`. Another client can define its own `prod`. The bare name
`--conn prod` selects only a saved connection literally named `prod`.
There is no implicit shortcut for a client's first or only profile.

- Names are case-sensitive. Start an alias with a letter, digit or
  underscore. Later characters may also include dots and hyphens. Only the
  last slash separates the client name from the short alias.
- Use a single `aliases` object with unique keys. An alias cannot point to
  another alias or another client's profile. A qualified alias that matches
  a saved name is ambiguous. Rename the alias before using that selector.
  Existing saved names with slashes still work.
- The browser shows the saved profile and uses its production guard,
  history, bookmarks and session identity. Reports use its required masks.
  [Audit records](audit.md) and query page tokens use the same identity
  whether you use the alias or the saved name. Renaming an alias leaves
  that identity unchanged.
- Use exact saved names for `connections` changes, schema diff targets
  and the `profile` field in [MCP policies](mcp-policy.md). An alias
  grants no access. Shell completion keeps local names private.

## Try two synthetic clients

These Linux shell commands use a temporary configuration directory and two
SQLite files. Use a fresh shell and close it after the walkthrough.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
unset LAZYDB_DSN
mkdir -p "$XDG_CONFIG_HOME/lazydb/reports"
export NORTH_DEMO="sqlite:$XDG_CONFIG_HOME/north.db"
export SOUTH_DEMO="sqlite:$XDG_CONFIG_HOME/south.db"
python3 - <<'PY'
import os, pathlib, sqlite3
root = pathlib.Path(os.environ["XDG_CONFIG_HOME"])
for name, amount in [("north", 12), ("south", 34)]:
    with sqlite3.connect(root / (name + ".db")) as db:
        db.execute("CREATE TABLE orders (id INTEGER PRIMARY KEY, amount INTEGER)")
        db.execute("INSERT INTO orders VALUES (1, ?)", (amount,))
PY
echo 'SELECT amount FROM orders WHERE id = {{id:int}}' > "$XDG_CONFIG_HOME/lazydb/reports/order.sql"
lazydb config path
```

Save this JSON at the printed path. For an existing setup, add the
`clients` array alongside your existing settings and reference your own
names. The two clients here use the same report and give different queries
the same local label.

```json
{
  "active_conn_index": -1,
  "connections": [
    {"name": "north-live", "env": "NORTH_DEMO", "production": true},
    {"name": "south-dev", "env": "SOUTH_DEMO"}
  ],
  "snippets": {
    "north-orders": "SELECT id, amount FROM orders",
    "south-orders": "SELECT SUM(amount) FROM orders"
  },
  "clients": [
    {
      "name": "North",
      "profiles": ["north-live"],
      "aliases": {"orders": "north-live"},
      "queries": [{"name": "north-orders", "label": "Orders"}],
      "reports": [{"name": "order", "label": "By ID"}]
    },
    {
      "name": "South",
      "profiles": ["south-dev"],
      "aliases": {"orders": "south-dev"},
      "queries": [{"name": "south-orders", "label": "Orders"}],
      "reports": [{"name": "order", "label": "By ID"}]
    }
  ]
}
```

1. Run `lazydb config check`, then `lazydb`. In Connections, **/** filters
   by client or profile. Choose **North / north-live**. Look for **PROD**
   and the client and profile in the top bar.
2. Press **Ctrl+K**, type `Orders` and press **Enter**. This inserts the
   North snippet at the caret. **F5** opens the production review. Check
   the client, profile, database and SQL. **Esc** cancels and **Ctrl+Y**
   executes. Leave this draft open.
3. Press **Ctrl+B**, then **s**, or search for `clients` in **Ctrl+K**.
   Choose **South**. Browsing the list keeps the North tab active. Choose
   **Report  By ID** to see the template name and required parameters
   offline. It runs no SQL and creates no files.
4. Browse South again. Choose **Open south-dev** to connect in a fresh
   tab, then insert **Orders**. You should see the sum query. Browse North
   and select **Tab 1** to resume the original draft and selection.

Use **↑/↓** and **Enter** in the picker. **Backspace** with an empty
filter returns to the clients list. **Esc** closes it. Opening a profile
always starts a new tab, and choosing an existing tab resumes it. Client
queries require an active tab for that client. Snippets outside all groups
stay available in every tab.

## Manage clients and environments

Each environment is a saved connection profile. Press **Ctrl+E** in
Connections before opening a database, or in either level of the
**Ctrl+B**, **s** client browser. In the command palette (**Ctrl+K**),
search for `manage` and choose **Manage clients and environments**.
The manager shows the active tab separately from the profile being edited.
**PROD** on a profile is its saved setting. The active tab may also have
inherited a guard from an alias.

Type to filter each list. Use **Up/Down**, **Page Up/Down** or **Home/End**
to move. **Ctrl+U** clears the filter or name. **Enter** selects or previews,
**Esc** goes back one step and **Ctrl+Y** saves only from the review.
Scroll the review to read long names and the effects on open tabs.
**Esc** at the menu returns to the original screen. Choose **Open** in the
client browser or select a connection separately when you're ready to connect.

For example, add another environment to the temporary North/South setup above
from the shell before starting the browser.

```sh
lazydb connections add north-test --env NORTH_TEST_URL
lazydb
```

The variable can stay unset while organizing the profile. In Connections
press **Ctrl+E** and try these changes. Review and save each separately.

1. Choose **Assign or move profile**, select `north-test`, then `North`.
2. Choose **Create client**, select `north-test` as its first profile and
   type `Sandbox`. This moves the profile from North. Each profile has one
   owner at most. The preview checks that both clients and their references remain valid.
3. Choose **Rename client**, select `Sandbox` and enter `Training`.
   Snippet and report references stay with the renamed client. Moving
   an individual profile leaves those references with its previous client.
4. Choose **Change production guard**, select `north-test` and check the
   **PROD off -> on** review. Turning it on also guards open tabs for that
   profile and their open aliases. Turning it off never removes a guard
   from an open tab. Duplicates and reconnects keep the guard. Close all
   guarded tabs for the target before expecting an unguarded connection.

After an assignment, move or rename, affected tabs appear as **Pinned**
in the command palette. They keep their original identity, drafts, history,
layouts and running requests. Client snippets require a tab for the current
owner. Open the profile again to use the new grouping. Old history and
layouts stay under the previous identity. Save drafts before closing pinned
tabs because they are skipped when saving the session.

Management changes the private configuration file atomically. It uses names
and flags without opening the keyring, changing credentials or running SQL.
If profiles or ownership changed on disk, restart the browser and review
again. A failed save leaves the running configuration unchanged.

## Offline discovery

```sh
lazydb clients --json
lazydb clients North --json
lazydb report describe order --json
```

The second command returns only North in the same envelope as the full list.

```json
{"clients":[{"name":"North","profiles":[{"name":"north-live","aliases":["North/orders"],"production":true,"status":"ok"}],"queries":[{"name":"north-orders","label":"Orders","status":"ok"}],"reports":[{"name":"order","label":"By ID","status":"ok"}]}]}
```

`clients [NAME]` accepts an optional exact name and output format. It ignores
`LAZYDB_DSN` and the remembered profile, never unlocks the keyring and lists
report filenames without opening the SQL files. No configured groups returns
`{"clients":[]}`. Check each reference before using it. Only profiles
with status `ok` and configured aliases include an `aliases` list. Each
entry is ready to pass to `--conn`. In the browser's client picker, filter
by an alias or the saved profile name.

| Status | Meaning |
| --- | --- |
| `ok` | The name resolves locally. Credentials, connectivity and report SQL remain unchecked. |
| `missing` | The referenced name was removed, renamed or never defined. |
| `ambiguous` | Several saved connections have this exact name. |
| `invalid` | The profile fails offline validation. |
| `unavailable` | The reports directory cannot be listed. |

`lazydb config check` fails for unresolved references. Correct them and
restart the browser. A missing reference cannot open a different resource.
After reviewing the template and target, try the same alias on both clients.
These read-only previews return `12` for North and `34` for South.

```sh
lazydb --conn North/orders report preview order --param id=1 --json
lazydb --conn South/orders report preview order --param id=1 --json
```

Production prompts apply to the browser. Offline discovery shows the
profile's own flag. A browser tab can also inherit the guard from another
profile using the same connection. Mark every saved production profile.

## Add profiles to existing clients

With the two fixtures above, save another profile for each client. The
first command reuses the North environment variable. The second points
directly to the South SQLite file.

```sh
lazydb connections add north-reports --client North --env NORTH_DEMO --production --json
lazydb connections add south-local --client South --sqlite "$XDG_CONFIG_HOME/south.db" --json
lazydb clients --json
lazydb config check
```

The first receipt is `{"action":"add","client":"North","name":"north-reports"}`.
Open `lazydb` to see **North / north-reports** marked **PROD** and
**South / south-local** in Connections. Omitting `--client` leaves the
client lists unchanged and omits `client` from the receipt.

Use `--client` with `--env`, `--sqlite`, [`--secret-ref`](1password.md), [`--op-item`](1password-fields.md) or [`--keyring`](keyring.md).
Server profiles can also use [`--ssh`](ssh.md). Lazydb checks the exact
client name and profile ownership before prompting for a URL. An unknown
client or a name reserved by another client fails without saving anything.
If the requested client already lists the profile as `missing`, adding it
restores that reference in place.

Lazydb saves the profile and membership together without connecting. If
the save fails after a new keyring entry was created, lazydb removes that
entry and reports any cleanup failure.

## Naming and persistence

- Names are exact and case-sensitive. Each client needs a unique name.
  A profile can belong to one client. Use
  separate named profiles for different clients sharing a database.
- Queries reference snippet names. Reports use the filename without
  `.sql`. Within each client and resource kind, names and display labels
  must be unique. Omitting `label` displays the resource name.
- Clients never set a default target. Starting without a target opens
  Connections if the remembered profile belongs to a client. An explicit
  `--conn NAME`, [session review](sessions.md) and ungrouped profiles
  retain their usual flows. One-off URLs have no client.
- The client and profile form part of the local identity for [history](history.md),
  [favorites](favorites.md), [bookmarks](bookmarks.md), [table layouts](columns.md)
  and saved sessions. Grouping, moving or renaming a
  client starts a separate history and skips earlier session drafts for the
  affected profile. Save any needed drafts first. Old history can remain
  on disk. Browsing a client never saves a client selection.

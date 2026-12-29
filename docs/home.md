# Home

Press **H** in Connections, **Ctrl+B** then **0** in a workspace, or
choose **Home** in **Ctrl+K**. **Esc** returns to the same screen, with
your tab, selection and SQL draft in place.

To start here, run `lazydb config path` and add `"home": true` alongside
`"connections"`. Launch `lazydb` without a target. The remembered connection
stays closed until you pick a profile. An explicit `--conn`, `--demo`,
`--sqlite`, `--dsn` or nonempty `LAZYDB_DSN` still opens directly.
If a [saved session](sessions.md) is available, its review comes first.
**Esc** skips it and opens Home. Remove the setting or set it to `false`
to restore the usual startup.

## Pick up work from Profiles

Press a shortcut or click its summary. **Esc** returns to the original
profile selection. Switch away from Profiles and back to refresh the snapshot.

| Key | What you can do |
| --- | --- |
| **Ctrl+S** | On a grouped profile, star or unstar its [client](clients.md). This saves the client's `"favorite": true` setting in your config. |
| **f** Starred | See profiles belonging to starred clients. Choose a profile explicitly with **Enter** or a click. |
| **p** Pending | Resume a waiting draft review in this tab or find a pending MCP call by its short ID. |
| **r** Reports | Check up to 20 recent report outcomes, newest first. **Enter** shows the source and where to find the record. |

Draft reviews still require the usual confirmation. To include published
[MCP activity](activity.md), set `LAZYDB_ACTIVITY=1` on the browser and the
publishing server. **Pending** lists up to 50 waiting calls, oldest first.
A **+** means more are waiting. Use **4** in `lazydb activity` to locate
the call, then decide in the private inbox already receiving it. Home
never starts a listener or approves a request. MCP report and export
outcomes come from the last 50 completed calls within 30 minutes.

To include [CLI report history](report-history.md), set
`"home_receipts": true` at the top level of your config. Only exports
previously saved with `--keep-receipts` appear. This setting is independent
of SQL history. Home opens existing local metadata read-only and leaves
the exported files alone. The overview shows no SQL, task labels, input
values, file paths or result rows.

Before connecting, the snapshot covers all profiles. In a workspace it
covers just the saved profile or demo. A temporary target or a tab pinned
to an old client cannot be matched safely. **off** means the source is
disabled, **0** or **none** means no matching entries, and **unavailable**
means Home couldn't read or scope the data. A **\*** after the latest
outcome means only one of the two enabled sources could be read.

### Try a starred client and a truncated report

This Linux example stores a synthetic export under a temporary config
directory. It leaves activity and SQL history off.

```sh
(
  unset LAZYDB_DSN LAZYDB_ACTIVITY
  export XDG_CONFIG_HOME="$(mktemp -d)" HOME_READER=demo:
  mkdir -p "$XDG_CONFIG_HOME/lazydb"
  cat > "$XDG_CONFIG_HOME/lazydb/config.json" <<'JSON'
{
  "home": true, "home_receipts": true,
  "connections": [{"name": "reader", "env": "HOME_READER"}],
  "clients": [{"name": "North", "profiles": ["reader"], "favorite": true}]
}
JSON
  echo 'SELECT id FROM orders ORDER BY id' | lazydb --conn reader report \
    --csv "$XDG_CONFIG_HOME/orders.csv" --limit 2 --keep-receipts 5 --json
  lazydb
)
```

Press **r** and **Enter** to check the truncated receipt. Press **Esc**
twice, then **f**. The starred North profile is still closed. Press
**Ctrl+S** to remove the star and **Esc** to see the full list again.

## Try it without a database server

This Linux example uses a temporary configuration, a sample query and a
saved report. It leaves your regular settings alone.

```sh
(
  unset LAZYDB_DSN
  export XDG_CONFIG_HOME="$(mktemp -d)"
  mkdir -p "$XDG_CONFIG_HOME/lazydb/reports"
  echo '{"home":true,"snippets":{"Orders":"SELECT id, total FROM orders"}}' > "$XDG_CONFIG_HOME/lazydb/config.json"
  echo 'SELECT id, total FROM orders WHERE id >= {{first:int}}' > "$XDG_CONFIG_HOME/lazydb/reports/orders.sql"
  lazydb
)
```

1. **Tab** to **Reports** and press **Enter** on `orders`. Check the
   required parameter offline. **Esc** returns to the same report.
2. Press **s** to open the in-memory demo with the example SQL ready to
   review. Press **Ctrl+B**, **0**, then **Tab** twice to find **Queries**.
   Select **Orders** with **Enter**. The new draft waits for **F5**.
3. Return to Home and choose **Reports** → **orders** again. The connected
   [report form](browser-reports.md) requires a separate review before
   preview or export. **Esc** leaves the draft in place.
4. For a grouped example, add `"home": true` to the temporary
   [North and South configuration](clients.md). Filter **Profiles** with
   **/** then `north`. Look for **PROD** before connecting.

## Navigation

| Key | Action |
| --- | --- |
| **Tab** / **Shift+Tab**, **→** / **←** | Next / previous section |
| **↑** / **↓**, **k** / **j** | Move the selection |
| **Page Up** / **Page Down**, **Home** / **End** | Move a page or jump to either end |
| **/**, **Ctrl+U**, **Esc** | Filter this section, clear the text, exit the filter |
| **Enter** | Choose the highlighted row |
| **c**, **s** | Open Connections or the demo |
| **Esc**, **q** | Go back or quit |

Click a section or row, or use the wheel to move. On narrow terminals,
click **<** or **>** around the current section. Home uses the current
appearance and works at 32×12 with `NO_COLOR=1` and motion disabled.

## What each section opens

- **Profiles** groups saved names by client, followed by ungrouped profiles.
  **PROD** marks a saved production guard. The active tab can inherit an
  additional guard from an alias. Selecting a profile opens a fresh tab.
  **Tabs** appears when several tabs are open. Choose one to resume it.
- **Favorites** uses the connected tab's [stars](favorites.md). Selecting
  a table or view checks the live catalog before opening it.
- **Queries** lists snippets and offers [query bookmarks](bookmarks.md)
  for a connected profile or the demo. A client's snippets require an
  active tab for that client. Choosing a snippet opens a new SQL draft.
- **Reports** shows local template names and client labels. Select a
  report to describe it offline or, on a matching connection, to open
  the usual review form with that profile's required masks.
- **Recent** appears only with [SQL history](history.md) enabled. It lists
  the connected tab's saved SQL newest first. Starred SQL also appears in
  **Favorites**. These sections can display sensitive SQL literals. Choosing
  a statement opens it in a new draft without running it.

Home uses local information while you browse. It never resolves saved
credentials just to list profiles. Opening Home enables no history,
session storage or report receipts.

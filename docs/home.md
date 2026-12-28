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

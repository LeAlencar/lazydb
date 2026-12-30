# Check saved connections together

In **Connections**, press **Ctrl+T** outside the search field. In a tab,
press **Ctrl+K**, type `health` and choose **Connection health**.
The panel opens offline. No profiles are marked. Opening the panel,
filtering and moving the cursor do not resolve credentials or contact a
database. Existing tabs and their work continue independently.

1. Type part of a public profile name, client or qualified alias such as
   `North/prod`. Each alias points to the same row as its saved profile.
   **PROD** marks that profile's production flag.
2. Use **Up/Down**, **Page Up/Down** or **Home/End** to move. Press
   **Space** to mark or unmark a profile. **Ctrl+U** clears the filter.
   Marks survive filtering. Check the count beside **Enter** and clear the
   filter to review all marked rows.
3. **Enter** checks all marked profiles once. Press **Ctrl+X** to cancel
   the queue and outstanding checks. **Esc** also cancels and returns to
   the previous screen. Another **Enter** after completion checks the marked
   profiles again, reading their credentials afresh.
4. **Ctrl+R** cancels checks, clears marks and rebuilds the list from the
   browser's current configuration. Restart lazydb for edits made outside
   the browser.

Each check uses the same read-only open as `lazydb --conn NAME ping`,
including any saved SSH route. This can prompt for credentials. The driver
performs its connection probe and lazydb closes the connection without
opening a tab, loading a catalog or submitting editor SQL. Up to three
checks run at once, with a 15-second deadline per dispatched check.
An OS keyring or driver can take longer to unwind. Its slot stays occupied
until it returns, and a late connection is closed.

## Read the result

A valid profile starts as `unchecked`. The engine can be `unknown` until
the driver opens. Marked rows progress from `queued` through `checking`
to `ok`, `failed`, `timeout` or `cancelled`. A single failure leaves the
other checks running. An `invalid` row cannot be marked. Check that the
profile has a unique public name and valid settings. If a definition
changes during a check, its old result is ignored. Reset a `changed` row
before marking the updated profile.

Latency includes credential resolution and connection setup. **Last OK**
shows the most recent success in local time, even after a later failure.
On a narrow terminal, move to a row to read its engine, latency and last
success below the list. The browser keeps these readings only in memory
for the current session and saved definition. It never polls.

## Try two local profiles

Run this in a fresh Linux shell with Python 3. The first profile uses a
temporary SQLite file. The second deliberately refers to an unset variable.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
unset LAZYDB_DSN HEALTH_MISSING
mkdir -p "$XDG_CONFIG_HOME/lazydb"
export HEALTH_LOCAL="sqlite:$XDG_CONFIG_HOME/test.db"
python3 -c 'import os, sqlite3; sqlite3.connect(os.environ["XDG_CONFIG_HOME"] + "/test.db").execute("CREATE TABLE sample(id INTEGER)")'
cat >"$XDG_CONFIG_HOME/lazydb/config.json" <<'JSON'
{
  "active_conn_index": -1,
  "connections": [
    {"name":"local","env":"HEALTH_LOCAL","production":true},
    {"name":"offline","env":"HEALTH_MISSING"}
  ],
  "clients":[{"name":"North","profiles":["local"],"aliases":{"prod":"local"}}]
}
JSON
lazydb
```

Press **Ctrl+T**, type `North/prod`, mark **PROD local** with **Space**,
then press **Ctrl+U**, **Down**, **Space**, **Enter**. Expect `SQLite` and
`ok` for **local** and `failed` for **offline**. Close and reopen the panel.
The readings remain and the selection is empty.

The focused tests also exercise delayed drivers and a fake provider.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestHealth' -count=1 -v
```

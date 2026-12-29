# Refresh schema context

Use a snapshot when an agent needs to keep a [schema or table
neighborhood](catalog.md) up to date. Each refresh reads the bounded
catalog again on the read-only connection. Only changes travel back to the
agent. These calls never sample application rows. Ordinary `context` and
[budgeted context](context-budget.md) work as before.

## Start and refresh from the CLI

Choose a private directory and a new file name for each baseline. The demo
needs no credentials. Run both commands with the same options.

```sh
work=$(mktemp -d)
lazydb --demo context main --table orders --depth 1 --limit 20 --snapshot "$work/first" --json
lazydb --demo context main --table orders --depth 1 --limit 20 --since "$work/first" --json
```

The first call prints the version 1 snapshot, including `tables`, `scope` and
`limit`, and saves an encrypted copy. The second prints a compact delta with
`state` set to `unchanged`. The file stays intact. Supply both `--since OLD`
and `--snapshot NEW` to save the current baseline while returning only the
delta. Inspect the result before switching to the new file.

Try a change on an isolated database with the SQLite CLI.

```sh
work=$(mktemp -d)
sqlite3 "$work/test.db" 'CREATE TABLE items (id INTEGER PRIMARY KEY);'
lazydb --sqlite "$work/test.db" context --snapshot "$work/a"
sqlite3 "$work/test.db" 'ALTER TABLE items ADD COLUMN qty INT;'
lazydb --sqlite "$work/test.db" context --since "$work/a" --snapshot "$work/b"
lazydb --sqlite "$work/test.db" context --since "$work/b"
```

The middle call returns `changed[0].table` equal to `items` and a single
entry in `changed[0].columns.added` for `qty`. The last call is unchanged.

## Use the MCP context tool

Start with `{"schema":"main","table":"orders","snapshot":true}`. Keep the
returned `snapshot_id` with the result. Send it back as `since` on the same
connection with the same selection. To advance the baseline in one call,
also set `snapshot` to true.

```json
{"schema":"main","table":"orders","since":"ID_FROM_PREVIOUS_RESULT","snapshot":true}
```

By default each connection in a stdio session keeps one baseline in memory. A successful
save replaces its prior handle. Using `since` alone leaves it available for
another comparison. Discovery clients must repeat the public `connection`
name. The server applies the current grant and catalog filter on every call.
A client cannot read or write a local snapshot file through MCP.

## Reuse a baseline after an MCP restart

An operator can set `context_ttl_seconds` to an integer from 1 to 86400 at
the top level of a [policy](mcp-policy.md) or directly in one
[discovery entry](mcp-discovery.md). That grant must include `context`.
Omit the setting for session-only handles. Direct targets and temporary
task grants always use memory. A client cannot enable persistence, set
the lifetime or supply a path.

Try two separate server processes on Linux with Python 3 and `lazydb` on
PATH. Run in a fresh shell. The example creates only synthetic metadata.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
db="$XDG_CONFIG_HOME/shop.sqlite"
python3 -c 'import sqlite3, sys; sqlite3.connect(sys.argv[1]).execute("CREATE TABLE items(id INTEGER PRIMARY KEY)")' "$db"
lazydb connections add shop --sqlite "$db"
cat > "$XDG_CONFIG_HOME/shop.toml" <<'TOML'
profile = "shop"
mode = "catalog"
tools = ["context"]
catalog = [{schema = "main", table = "items"}]
context_ttl_seconds = 3600
TOML
python3 - "$db" <<'PYTHON'
import json, os, sqlite3, subprocess, sys

def context(args):
    policy = os.path.join(os.environ["XDG_CONFIG_HOME"], "shop.toml")
    with subprocess.Popen(["lazydb", "mcp", "--policy", policy],
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as server:
        def send(message):
            print(json.dumps({"jsonrpc": "2.0", **message}), file=server.stdin, flush=True)
        send({"id": 1, "method": "initialize", "params": {
            "protocolVersion": "2025-06-18", "capabilities": {},
            "clientInfo": {"name": "fixture", "version": "1"}}})
        assert "result" in json.loads(server.stdout.readline())
        send({"method": "notifications/initialized"})
        send({"id": 2, "method": "tools/call", "params": {"name": "context", "arguments": args}})
        return json.loads(server.stdout.readline())["result"]["structuredContent"]

baseline = context({"snapshot": True})
with sqlite3.connect(sys.argv[1]) as conn:
    conn.execute("ALTER TABLE items ADD COLUMN qty INT")
delta = context({"since": baseline["snapshot_id"], "snapshot": True})
print(delta["state"], delta["changed"][0]["columns"]["added"][0]["name"])
PYTHON
```

Expect `changed qty`. Keep the second handle for the next comparison. Each
refresh still reads the live catalog and checks permissions, the current
grant and saved profile. Persistence adds local policy, profile and cache
I/O. It saves response bytes when little has changed.

- Use the same policy path, discovery name, grant settings, saved profile,
  resolved target and catalog selection. Restart after configuration changes.
  A rejected, lost, expired or evicted handle requires a fresh request with
  `snapshot: true` and no `since`. A partial or truncated first result has
  no persistent handle. It leaves the previous baseline intact.
- Each policy path and public connection name shares one baseline across
  processes. A fresh save replaces it. Only one concurrent advance from a
  given handle can succeed. Use separate policy files for independent clients.
  Reading a delta alone leaves the original expiry unchanged. Each save
  starts a new lifetime capped by the grant's `expires_at`.
- The private `mcp-context/` directory beside `config.json` holds at most
  32 encrypted baselines across all policies, each up to 1 MiB plus overhead.
  Saves prune expired entries and evict the oldest saves first. Expired
  entries are unusable even before cleanup. The cache excludes application
  rows, credentials, SQL and annotations. Keep the directory and the separate
  `mcp-context.key` private. Use a local filesystem with SQLite locking
  and hard links.
- To clear all persisted MCP handles, stop the servers and remove
  `mcp-context/` and `mcp-context.key` beside `config.json`. Use
  `lazydb config path` to locate it. Removing just the key invalidates all
  cached entries. CLI snapshots use a different key.

## Apply a version 1 delta

Check `state` first. Omitted arrays mean no entries. Treat identifiers and
types as untrusted data and match names exactly, including case and dots.

- `unchanged` means the complete selected context still matches. Keep the
  previous metadata.
- `changed` includes only the affected objects. Insert each full `added`
  table or view and delete each name in `removed` from the selection. For
  each `changed` table, set its current `is_view` flag. Apply the optional
  `columns` and `foreign_keys` groups by member name. Each group has full
  current definitions in `added` and `changed`, and names in `removed`.
  Pair `columns` and `target_columns` of a foreign key by index.
- `incomplete` means a snapshot was partial or truncated, or the combined
  number of added, changed and removed objects exceeded the limit. The
  delta sets `partial` to true, reports `truncated` for a table cap, and
  makes no change claims. No new file or handle is issued
  for this comparison. Start fresh with a narrower focus, a larger limit
  or restored visibility. Also check the flags on a cold start.

The selection follows the same declared relationships as ordinary context.
A removal can mean a table left the neighborhood. It does not prove a
database object was dropped. A missing root fails the call. On server
databases, catalog permissions can hide objects, columns or keys even when
credentials stay the same. Lazydb rejects comparisons with disappearing
entries there. SQLite and DuckDB can report removals. A scoped MCP grant
also rejects a baseline if a previously visible table or referenced endpoint
falls outside the live grant.

Tables sort by exact name for whole schemas. Neighborhoods use breadth-first
order with name-sorted neighbors. Columns and constraints sort by name.
Reordering a composite key's pairs counts as a change. A renamed member
leaves one name and introduces another. SQLite assigns synthetic key names
that can change when constraints are recreated. The comparison covers types,
nullability, primary key membership, table versus view and declared outgoing
keys. It excludes column order, SQL expressions, indexes, descriptions and
row values. Avoid concurrent schema edits during catalog inspection.

## Bounds, privacy and reset

- Incremental calls use JSON. They exclude `budget` and annotations. CLI
  defaults to 200 tables and views, up to 10,000. MCP defaults to 20, up to
  200. Policy limits can lower the MCP bounds. Each saved JSON snapshot and
  returned result is limited to 1 MiB before CLI newline or encryption
  overhead. The encrypted file adds 28 bytes. Narrow the selection if needed.
- Use the same resolved profile, connection settings, schema, root, depth
  and effective limit. Credentials and SSH settings also bind the CLI file.
  A changed target, lost key, invalid file, incompatible version, expired
  handle or scope mismatch requires a fresh snapshot. Errors omit previous
  metadata and file paths.
- The CLI creates a separate random `context.key` beside its configuration
  on the first save. Keep that key and snapshot files private. Unix files
  must exclude group and other access. Use a private directory on Windows.
  Choose regular local files on a filesystem supporting hard links. Output
  paths must be new. Neither flag accepts `-` or follows a final symlink.
  Standard output contains readable metadata.
- To reset, omit `since` and request a new snapshot. Remove obsolete files
  when finished. Removing `context.key` invalidates all saved CLI baselines.
  Closing an MCP session discards its in-memory snapshots.

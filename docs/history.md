# Persistent SQL history

History on disk is off by default. To enable it, run `lazydb config path`,
add `"history": true` at the top level of that JSON file alongside
`"connections"`, and restart lazydb. Keep it off if you enter sensitive SQL.
**Saved statements are plain text**, including comments, passwords and other
values you type into SQL.

## Finding a query

Press **F3** or choose **Search SQL history** in **Ctrl+K**. Type to filter
and use the arrows to select a statement. **Ctrl+S** toggles its star,
**Ctrl+D** removes it from saved history and **Enter** loads the complete
SQL into the editor without executing it. A file or unsaved draft stays
open in its own [SQL buffer](sql-buffers.md).
**Esc** leaves the draft untouched. **Ctrl+P** and **Ctrl+N** still navigate
the current buffer's in-memory history while editing.

An empty search lists favorites first, with the most recently run query first
in each group. Type characters in order to find a match anywhere in the SQL.
For example, `cstm` matches `SELECT * FROM customers`. Search ignores case
and ranks closer matches higher. Repeating the same SQL updates its position
and keeps its favorite flag.

Each connection keeps up to 200 distinct statements, including favorites.
When space runs out, lazydb removes the oldest entry without a star. If all
200 are favorites, remove a star or delete an entry to make room. Blank
queries and statements larger than 16 KiB are skipped. Saved SQL is never
truncated.

## Storage and privacy

Lazydb uses a local SQLite file named `history.db` beside `config.json`.
On Unix, lazydb creates the file with mode `0600` and refuses to open it
when group or other users have access. On Windows, the file inherits
permissions from its directory.

Ungrouped sessions using the same resolved connection string share history.
[Client workspaces](clients.md) also include the client and profile in the
history key, so aliases for different clients keep separate histories. Lazydb
stores a SHA-256 fingerprint of the connection string as the lookup key.
Connection strings, profile names and separate credential fields are omitted.
Changing a password or connection option can start a separate history.
SQLite file names are resolved to absolute paths before computing the key.

To stop saving history, remove the setting or set it to `false` and restart.
Existing entries remain on disk. To clear all saved queries and favorites
for every connection, close all lazydb sessions and remove `history.db` from
the configuration directory. Backups may still contain earlier copies.

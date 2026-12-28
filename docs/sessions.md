# Restore workspaces after a restart

Session storage is off by default. Run `lazydb config path` and add a
top-level `session` object alongside your existing `connections`.

```json
{
  "session": {
    "enabled": true,
    "drafts": false,
    "filter_values": false
  }
}
```

Run `lazydb config check`, then start `lazydb` without a target. Choose a
saved profile, open tables and quit normally. On the next launch, review
the profile and table names. **Ctrl+Y** reconnects the listed tabs and reads
fresh table data, including in background tabs. **Esc** skips restoration
and opens Connections. With sessions enabled, an absent or unusable snapshot
also opens Connections, even if the config has a last active profile.

An explicit `--conn`, `--dsn`, `--sqlite`, `--demo` or nonempty `LAZYDB_DSN`
bypasses session loading and saving for that run. Scripts, MCP and other
non-interactive commands leave the snapshot alone.

## What comes back

Each saved tab keeps its profile name, open table and view, sort, pinned
column, focused pane, divider sizes, explorer visibility and editor layout.
Duplicate tabs have separate drafts. The active tab is remembered. Browsing
starts on the first page. Previous results, row positions, page keys,
navigation history and unfinished edits are discarded.

- **Drafts** are off by default. Set `drafts` to `true` to save the current
  [SQL buffer](sql-buffers.md) text in each tab, including comments, literals
  and previously submitted SQL. File paths and other buffers are omitted.
  Restoration only fills the editor. Review the target and press **F5** to
  run the draft. Production profiles still require confirmation.
  [SQL history](history.md) has its own setting.
- **Filter values** are off by default. Filters you enter with **f** that
  use IS NULL or IS NOT NULL need no value. Set `filter_values` to `true`
  to include typed operands, including ranges and lists. Matching a cell
  with **=** and following a relationship can copy values from a row. Those
  filters always stay in memory. If any predicate is omitted, lazydb selects
  the table in the explorer and waits for you to open it manually.

Lazydb looks up unique profile names again and checks a SHA-256 fingerprint
of the name, resolved connection string and SSH route before connecting.
Changing an environment target, password or jump host can cause a tab to be
skipped. A missing keyring entry also skips that tab. A fingerprint checks
connection settings and cannot detect a server or file replaced at the
same address. Verify your profiles before approving a restore.

For [client workspaces](clients.md), the fingerprint also includes the client
name. Grouping, ungrouping or reassigning a profile skips the previous tab
and its draft, even if the database address is unchanged.

Removed, renamed or ambiguous profiles are pruned on the next session-enabled
launch. A missing table is skipped. If a sort or filter column has disappeared,
lazydb leaves the table closed so you can review it. An unavailable pin is
discarded. A draft can still refer to old columns, so review it before running.

## Storage and privacy

**The snapshot is plain text.** Profile names, table and column names and
any opted-in text may be sensitive. Lazydb does not copy connection URLs,
credential fields, command arguments or result sets into the session.
It skips text resembling connection strings or command options, which can
also omit ordinary SQL. This check cannot detect arbitrary secrets. Keep
both text options off if you handle private data, passwords or tokens.
A person with file access can also test guesses against a target fingerprint.

The last normal exit with named workspaces replaces `session.json` beside
`config.json` atomically. The file is limited to 512 KiB and eight tabs.
The first tabs are kept, reserving room for the active named tab. Drafts
over 16 KiB are omitted whole. Each table allows 32 filters, 100 operands
per list and 8 KiB of column and operand text in total. Lazydb expires and
removes the snapshot after seven days on the next session-enabled launch.
There is no background cleanup or crash recovery.

On Unix the file is created with mode `0600`. Lazydb refuses symlinks and
files accessible to group or other users. On Windows, protect the configuration
directory with account permissions. If the snapshot is unreadable, malformed
or incompatible, lazydb leaves it alone and disables saving for that run.

To remove previously saved drafts or filter values, turn off the corresponding
option and launch once with sessions still enabled. To disable sessions,
remove `session` or set `enabled` to `false`. This stops all access to the file.
To erase the snapshot immediately, close all lazydb instances and delete
`session.json`. Backups and SQL history can still contain earlier text.

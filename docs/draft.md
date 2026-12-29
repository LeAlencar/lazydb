# Review an agent's SQL in the terminal

Ask the agent for plain SQL in a local file. Keep credentials with the
operator. In your terminal, choose the target and open an editable copy.
The browser connects and loads the catalog. It leaves the proposal in
**\*Draft 1** with no results and no entry in SQL history.

## Try the demo

Save this as `proposal.sql` in a new directory.

```sql
SELECT name, city FROM customers WHERE customer_id = 2;
SELECT id, total FROM orders WHERE customer_id = 2 ORDER BY id;
```

```sh
lazydb draft --demo -f proposal.sql
```

1. Check **demo / main** in the SQL header. Both statements are editable.
   Press **Ctrl+F** for more room.
2. Put the caret in the first statement. Press **F6** to see João in Belém.
   Change the first `2` to `3` and press **F6** again to see Akira in Tokyo.
3. Press **Ctrl+C** and **Ctrl+Y** to discard the copy and quit.
   The source file is unchanged.

To hand off a stream, pipe SQL to the same command. The editor reads keys
from the controlling terminal after the pipe closes.

```sh
printf '%s\n' "SELECT 'São Paulo' AS city;" | lazydb --demo draft
```

## Choose a saved target

```sh
lazydb draft --conn staging -f proposal.sql
```

Use a saved profile name or a configured [client alias](clients.md).
Verify the resolved profile in the SQL header and look for **PROD** in
the top bar. Widen the terminal if the label is shortened. Each launch
requires exactly one of `--demo` or `--conn NAME`. The remembered profile
and `LAZYDB_DSN` cannot supply a default target. Connection options in
the proposal remain editor text.

Review the entire draft before submitting any part of it. **F5** runs
the whole buffer. **F6** runs the [selection or current statement](statements.md).
On production targets **Ctrl+Y** confirms the displayed SQL and **Esc**
cancels the prompt. **Ctrl+X** cancels a running query. A cancellation
cannot guarantee rollback. A writable profile can execute writes.

## Input and privacy

- Use a regular UTF-8 file with `--file PATH` or `-f PATH`. Omit the flag
  or use `-f -` for redirected stdin. The editor requires terminal output.
  For an offline listing, use `lazydb sql -f proposal.sql`.
- Supply nonblank SQL up to 1 MiB and 10,000 lines. An initial UTF-8 BOM
  is removed and CRLF becomes LF. Use spaces and ordinary newlines.
  Symlinks, tabs, control characters, bidirectional controls and Unicode
  line and paragraph separators are rejected. SQL syntax can be incomplete.
- Each launch bypasses session restore and saving. **Ctrl+S** asks where
  to save the copy. Other [buffers](sql-buffers.md) keep separate drafts
  and results. After you submit SQL, the usual opt-in [history](history.md)
  setting applies.

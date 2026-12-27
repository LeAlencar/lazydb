# Watch a read-only query by key

Run this example in a terminal. It uses the built-in SQLite demo. The clock
changes on each refresh while the order IDs stay fixed.

```sh
printf '%s\n' 'SELECT id, status, CURRENT_TIMESTAMP AS observed FROM orders ORDER BY id' |
  lazydb --demo watch --interval 2s --key id
```

Review the SQL on screen, then press **Enter** to start or **q** to cancel.
Use ↑ and ↓ or Page Up and Page Down to read longer queries. Watch reads
the file or pipe once. Editing the file takes effect only after you restart.

For a file and a composite key, use a saved read-only profile and a query
that returns both key columns.

```sh
lazydb --conn staging watch -f orders.sql --key tenant_id --key id --interval 10s --limit 500
```

Choose stable, unique keys and a deterministic `ORDER BY`, especially when
the result can exceed the limit. Column names are case-sensitive. As in
[offline diff](diff.md), equality compares exact text or SQL NULL. A NULL
key matches NULL. Empty text and the text `"NULL"` are distinct.

## Read the view

The first valid result sets the baseline. Later refreshes compare against
the last successful result. The top bar shows its local time. Static labels
remain visible without color, with no blinking or animation.

| Marker | Meaning |
| --- | --- |
| `+ new` | A new key. All its cells are highlighted. |
| `~ edit` | One or more cells changed. Each shows `~ current ← previous`. |
| `- gone` | The key disappeared. Its previous values stay for one refresh. |
| `? prev` / `? now` | The row appeared on one side and the other side was truncated. Its absence is uncertain. |
| `·` | Baseline or unchanged row. |

**Incomplete** means either result hit the row limit with more rows available.
Matching keys still compare normally. Duplicates outside the returned rows
cannot be detected. A missing key column, duplicate key or label, changed
column set, oversized result, timeout or disconnect leaves the last valid
view and timestamp in place. Watch retries after the interval. Driver
errors are hidden because they can contain SQL or values.

- **p** pauses and cancels an in-flight read. Press **p** again to resume.
- **↑ ↓ ← →** or **h j k l** move. **Enter** toggles the full record.
  Selection follows the key across reordering. If the row disappears and
  its marker expires, record detail closes.
- **q**, **Esc** or **Ctrl+C** cancels the watch and exits.

## Limits

Watch requires terminal output and a controlling terminal for keys when
stdin supplies SQL. Supply a single reviewed `SELECT` or `VALUES` query,
optionally with a read-only `WITH` clause. The conservative SQL check may
reject dialect-specific syntax. The same [driver restrictions as query](../README.md#read-only-query-limits)
apply. Use a restricted database role and avoid functions with side effects.
The review and result screens contain the SQL and selected data.

- `--interval` is required, from 1 second to 1 hour. The delay starts when
  an attempt finishes. Reads never overlap. Each attempt gets a fresh
  `--timeout` of 15 seconds by default, up to 5 minutes.
- `--limit` defaults to 200 rows and accepts 1 to 1,000. Each result can
  have 64 columns, 256 bytes per label, 16 KiB per cell and 2 MiB total
  for labels and cell text. The SQL input limit is 64 KiB of UTF-8.
  Drivers can buffer data before these limits are checked. Select only
  the columns you need and bound large values in SQL.

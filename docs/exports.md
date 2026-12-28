# Export table rows or SQL results

Run `lazydb --demo`, press **Ctrl+K**, type `export` and choose a source
and format. The default saves a **snapshot of the loaded rows** with the
**visible fields** in their [F7 order](columns.md).

## Choose the rows

- **Export table page** starts with the current Data page, up to 200 rows.
  Check the table name, page number and row range. **Partial** means an
  earlier or later page exists. For example, on a 201-row table the second
  page shows `201–201`, `1 row` and `partial`. Saving that snapshot writes
  only row 201, even with exact counts disabled.
- Press **F2** to select **Full table**. After confirmation, lazydb runs a
  new read-only query for **all matching rows**, including earlier pages.
  It keeps the table filters, sort direction and primary-key tiebreakers.
  The file can reflect changes since the page loaded. Results stream in
  batches. A change to the source headers stops the export so you can
  refresh and review the new fields. Press **F2** again for a snapshot.
- **Export SQL results** starts with a snapshot of the selected
  [completed result](result-history.md), up to the editor's 1,000-row
  limit. A partial snapshot omits rows beyond that limit.
- Press **F2** for **Rerun SQL** to stream every row returned by the
  original read-only statement. This uses the SQL submitted for that
  result, including an **F6** selection or a result recalled with **F8**.
  The current draft is never submitted. Any limit in the SQL still applies.
  The database may have changed since the first run. Press **F2** again
  to keep the loaded rows instead.
- A local demo city filter applies only to the loaded rows. Clear it before
  requesting a full table read. When a read-only table query is unavailable,
  the prompt explains why and keeps the export on the snapshot.

SQL reruns require a single read-only query without parameters, such as
`SELECT` or `VALUES` with an optional read-only `WITH`. The driver's
read-only restrictions still apply. A write with `RETURNING` or a query
that used bound values can only be saved as a snapshot. Result history
does not retain the values needed to bind a second run.

To try both scopes in the demo, press **:** and **Ctrl+R**, then run this
query with **F5**.

```sql
WITH RECURSIVE numbers(n) AS (
  VALUES (1) UNION ALL SELECT n + 1 FROM numbers WHERE n < 1200
)
SELECT n FROM numbers ORDER BY n;
```

Choose **Ctrl+K → Export SQL results as JSON**. The snapshot shows
1,000 rows and **partial**. Press **F2**, enter `numbers.json` and review
the original SQL before confirming. The completed file has 1,200 rows
and `"truncated":false`. The grid still holds the first 1,000 rows.

## Choose the fields and destination

1. Press **F3** to switch between visible fields in display order and
   **all** fields in source order. All includes hidden fields. Scrolling,
   pinning and terminal width do not change the F7 order.
2. Press **F4** for masks. Use **↑/↓**, **PgUp/PgDn** or **Home/End** to
   select a field and **Space** to toggle its mask. Press **a** to select
   [all suggested masks](mask-suggestions.md) in the current field list.
   **Enter** returns to the path. Numbers identify original columns, so
   two fields called `name` can be masked independently. Check each
   occurrence you want to redact.
   Masked values become `[REDACTED]` in the file. SQL NULL stays NULL.
   Press **p** in the mask picker to [profile the loaded sample](stats.md#compare-columns-in-a-grid).
   Hidden and masked fields contribute no statistics. Press **q** to return.
3. Enter a new path such as `orders.json` and press **Enter** to review.
   Check the scope, destination, field order and any `[hidden]` or `[MASK]`
   markers. For a SQL rerun, check the target and the submitted statement,
   especially when the review shows **PROD**. Scroll with the same navigation
   keys. **←** or **Backspace** returns to the path and choices. **Esc** cancels
   the export.
4. Press **Ctrl+Y** to save the snapshot or confirm the new read and save.
   A rerun shows the number of rows written as batches finish. Check the
   final row count and whether the export is complete before using the file.
   While saving, press **Ctrl+X** or **Esc** to cancel. You can
   [switch tabs](tab-activity.md) and return for the outcome.

A change to the reviewed target or result invalidates the rerun. If the
column names or their order change, review a fresh result. A failed or
cancelled write removes the incomplete file. Your grid, selection and SQL
draft stay unchanged. Masks apply to this file only.
See [SQL rerun recovery](export-recovery.md#terminal-sql-rerun) for how to
reconnect and review a fresh export after a disconnect.

Relative paths start in the directory where you launched lazydb. The
directory must exist. The action selects the format regardless of the file
extension. Existing files and symbolic links are protected. On Unix, new
files request mode `0600`. On Windows, choose a directory with the permissions
you need. The save has a two-minute timeout.

## Choosing a format

**HTML** produces a printable, offline table with row and column counts. A partial result includes a warning.

**JSON** uses the same structure as `lazydb query --json`. Match each row
to `columns` by index, including repeated labels. SQL NULL becomes `null`.
All other values are strings. For example, a result with three columns
named `value` can distinguish missing, empty and literal text.

```json
{"columns":["value","value","value"],"row_count":1,"rows":[[null,"","NULL"]],"truncated":false}
```

For SQL results, `truncated` means the query returned more rows than the
editor loaded. For a table snapshot it includes missing earlier pages, even
on the final page. A successful full read sets `truncated` to `false`.

**CSV** has one header and one record per exported row. All text fields are
quoted, with embedded double quotes doubled. SQL NULL is an unquoted `\N`.
An empty string is `""`, and literal backslash-N is `"\N"`. Use JSON if
your CSV reader discards quoting before interpreting NULL. Check the prompt
for truncation because the CSV contains no summary row. The separate CLI
command `query --format csv` uses empty fields for both NULL and empty text.

CSV preserves values that spreadsheet programs may interpret as formulas.
When opening data from an unfamiliar source, import columns as text.

**Markdown** escapes table separators, formatting characters and HTML.
A line feed becomes `<br>`. SQL NULL appears as *NULL*, literal NULL as
plain text and empty text as a blank cell. A note follows a truncated
result. Use JSON to retain whitespace exactly across different renderers.

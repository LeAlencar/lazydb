# Run a saved report

Save a reviewed SQL statement once, then choose a connection, parameter values
and new output paths for each run. The template has no connection settings,
credentials or output configuration.

In the terminal browser, open **Ctrl+K** → [Saved reports](browser-reports.md)
to enter parameters, preview a sample and confirm a full export.

Use a separate [report preset](report-presets.md) to reuse typed defaults,
required masks, output formats and an HTML theme across preview and export.

For a report with a month or date parameter, [compare two periods by key](report-compare.md)
on one saved profile to see counts and numeric totals without printing rows.

For inserts and updates, [export one incremental window](incremental-reports.md)
with typed bounds and a private checkpoint for each saved profile and filter set.

## Discover and run

```sh
lazydb --help --json
lazydb report list --json
lazydb report describe sales --json
lazydb --conn client report run sales --param month=2026-12 --csv sales.csv --json
```

The first three commands work offline. The help JSON includes a `templates`
guide and the available destinations under `report.outputs`. Listing returns
names in sorted order, for example `{"reports":["sales"]}`. An absent reports
directory gives an empty list. Describing a report reads only that definition
and returns each parameter once, in order of first use.

```json
{"name":"sales","parameters":[{"name":"month","type":"month","required":true}]}
```

Use the names exactly as returned. Pass each required value once, in any
order. Add [`--dry-run`](report-dry-run.md) to `report run` to check the
bindings and output options offline. The run returns the usual [export receipt](receipts.md). Check
`metadata.completeness` and `metadata.masked_columns` before sharing the files.
Neither discovery nor the receipt prints the statement, supplied values or
database rows. Omit `--json` for interactive use or specify `--format table`.

## Create a template

In the terminal browser, choose **Ctrl+K** → [Report template editor](report-template-editor.md)
to save a copy of your SQL draft or edit an existing definition offline.

Run `lazydb config path` to locate `config.json`. Create a directory named
`reports` beside it and save the following as `reports/sales.sql` for a
database with a text `sale_month` column in `YYYY-MM` format.

```sql
SELECT order_id, total
FROM orders
WHERE sale_month = {{month:month}}
ORDER BY order_id
```

Here is a second example you can try with the built-in demo. Save it as
`reports/orders.sql`.

```sql
SELECT id, status, total
FROM orders
WHERE status = {{status:text}} AND total >= {{minimum:int}}
ORDER BY id
```

```sh
lazydb --demo report run orders --param minimum=50 --param status=paid \
  --csv orders.csv --html orders.html --title 'Paid orders' --limit 2 --json
```

The demo writes two rows to each file and reports `"truncated":true`.
Omit `--limit` to stream all matching rows. Choose new paths each time or
[generate filenames in an existing directory](report-output-directory.md)
with `--output-dir DIR --output-format csv --output-format html`.
Timeouts, cancellation, file permissions and cleanup follow the same rules
as [ad hoc SQL reports](reports.md). Existing `report -f PATH`, SQL arguments
and stdin remain available. Both `report run` and [`report preview`](report-preview.md)
accept the same `--param` values. Preview reads a bounded sample on an explicit
target and writes only to stdout.
The [dashboard command](dashboards.md) can share `--param` values across named reports.
Set [required masks on a saved profile](masking.md#require-masks-on-a-saved-profile)
to protect the same columns across previews, exports, dashboards and approved MCP runs.

## Definition and value rules

- Use a regular UTF-8 file up to 1 MiB. Report names are 1–64 ASCII letters,
  digits, underscores or hyphens and cannot start with a hyphen. Pass only
  the name, without a path or the `.sql` suffix. Symbolic links are excluded.
- Write `{{name:type}}` at a value position without quotes. Parameter names
  start with an ASCII letter or underscore, followed by letters, digits or
  underscores, up to 64 characters total. Reuse a marker with the same type
  to bind the same value again. A report can have zero markers.
- Missing, duplicate, unknown and incorrectly typed parameters fail before
  profile lookup or connection. Each flag splits at the first `=`. Shell
  quoting such as `--param 'label=North, floor=2'` preserves commas and spaces.
- The marker syntax supports values only. Keep identifiers, sort directions
  and other SQL syntax in the reviewed statement. There are no template
  expressions, scripts or environment substitutions.

| Type | Accepted input | Bound value |
| --- | --- | --- |
| `text` | UTF-8 without NUL, including empty text | String |
| `int` | Signed 64-bit base-10 integer | Integer |
| `bool` | `true` or `false` | Boolean |
| `date` | Valid `YYYY-MM-DD` | ISO date string |
| `month` | Valid `YYYY-MM` | Year and month string |

Write SQL for the selected engine. Use explicit casts where a database needs
a particular type. Oracle treats empty text as SQL NULL. The marker scanner
skips standard single-quoted strings, double-quoted, backtick and bracket
identifiers, `--` line comments and simple `/* ... */` comments. Use doubled
quotes for escapes. Avoid dialect-specific quoting and nested comments.
Native placeholders and unquoted `?`, `$`, `@`, braces and single colons are
reserved. PostgreSQL `::` casts are supported.

lazydb inserts driver placeholders and sends values separately on PostgreSQL,
SQLite, MySQL, MariaDB, SQL Server and Oracle. The same single read-only
statement rules apply as for [query](../README.md#read-only-query-limits).
Use a restricted account and review each file before running it. Keep secrets
out of SQL and command arguments, which can appear in shell history and
process listings. Use saved connection profiles for credentials. Output
files contain the selected data.

With `--json`, failures go to stderr with a message and a
[machine-readable error code](errors.md).
An invalid name, definition or argument returns status 2. Connection, query
and export failures return status 1. Database error details are withheld
because they can contain SQL, values or credentials.

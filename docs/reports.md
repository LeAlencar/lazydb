# Create private reports

Use `lazydb report` to run one read-only statement and save the rows to
`--csv FILE`, [`--pdf FILE`](pdf.md), `--html FILE` or [`--xlsx FILE`](xlsx.md).
You can combine formats. Each receives the same rows from one query.

Add [`--dry-run`](report-dry-run.md) to check the proposed export offline
before choosing a database or creating any files.

To [verify files before sharing](report-verify.md), add `--manifest delivery.json`
beside the outputs. Keep a trusted copy for `lazydb report verify delivery.json`.

Try this example in a directory where `orders.csv` and `orders.html` do
not already exist.

```sh
lazydb --demo report --csv orders.csv --html orders.html \
  --title 'Latest orders' --limit 3 --json <<'SQL'
SELECT id, status, total FROM orders ORDER BY id DESC;
SQL
```

With `--json`, stdout contains the [export receipt](receipts.md).

```json
{"row_count":3,"truncated":true,"files":["orders.csv","orders.html"],"metadata":{"scope":"query_result","completeness":"incomplete","limit":3,"output_truncated":true,"masked_columns":[]}}
```

`row_count` counts rows written to each file, excluding the header.
`truncated` is true only when another row was available beyond the limit.
An empty result still includes the column names. Human-readable output
uses a count and status such as `1 row · truncated by --limit`. Scripts
can check `metadata.completeness` and `metadata.masked_columns` before
using the files. An exact fit at the limit counts as complete.
Add [`--require-complete`](receipts.md#require-a-complete-export) to
discard every format and exit with status 1 if the export cap omits a row.

For longer runs in an interactive terminal, omit `--json` to see progress
on stderr.

Omit `--limit` to stream all rows. Opting into a [chart](charts.md) bounds all outputs to the same rows. For a repeatable report, put the SQL
in a file, use a saved connection and include an `ORDER BY` in the query.

```sh
lazydb --conn staging report -f revenue.sql --csv revenue.csv
lazydb --conn staging report -f inventory.sql --html inventory.html --title 'Inventory'
```

To hide whole columns in every output, [mask their labels](masking.md) with `--mask cpf,email`.

Use [`--contract FILE`](result-contracts.md) on `report` or `report run` to
check ordered labels, masked values, nullability and row counts before
delivery. A violation discards this run's files.

## File handling

Choose a distinct new path for each output in an existing directory.
Relative paths start in the working directory. Existing files and symbolic
links are protected. On Unix, lazydb requests mode `0600`. On Windows,
choose a directory with appropriate permissions. Wait for the command to
succeed before using either file. If the query or a write fails, or you
cancel with **Ctrl+C**, lazydb closes the outputs and attempts to remove
the files it created for that run. See [interrupted reports](receipts.md#interrupted-reports)
for exit status, cleanup and lost receipts. For verified deliveries, follow
the [manifest and ZIP recovery steps](export-recovery.md#manifest-verification-and-zip).

Reports contain the selected data in plain text. Choose columns and a
title suitable for the people who will receive the files.

## Choosing a format

For columnar data, add [`--parquet FILE`](parquet.md) or use it on its own.

**CSV** preserves raw values. Every text field is quoted, including the
header. Embedded double quotes are doubled. An unquoted `\N` means SQL
NULL, `""` means empty text and `"\N"` is literal backslash-N. Check the
command summary for truncation. The CSV has no footer.

**Import CSV columns as text in spreadsheets.** A spreadsheet can evaluate
raw values as formulas even when the fields are quoted.

**[PDF](pdf.md)** uses numbered pages with repeated headers, wrapped cells
and a shared `--title` with HTML. Check the page and font limits before
exporting large results.

**HTML** opens offline in a browser. The page includes the title, row and
column counts, a scrollable table and a warning if the result was truncated.
SQL NULL has a distinct label. Text, including column names and the title,
is escaped. The file has print styles and uses no scripts, remote assets
or tracking. lazydb does not add the SQL or connection details to the page.
Use a positive `--limit` for large results that might be slow to open in a
browser.

Use [a local report theme](report-themes.md) with `--report-theme FILE` to
brand the HTML. A nonempty `--title` overrides the title in the theme.

For a [snapshot of already loaded rows](exports.md), press **Ctrl+K** in
the browser and choose **Export table page as HTML** or **Export SQL results
as HTML**. The default saves the loaded rows without a query. **F2** offers
a fresh read of all matching table rows or a reviewed rerun of the
selected result's original read-only SQL when no parameters are needed.

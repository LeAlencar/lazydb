# Export an XLSX workbook

Use `--xlsx FILE` with [render](render.md) for existing rows or
[report](reports.md) for one read-only query. Choose new filenames in an
existing directory. The examples use different names so you can run them
together.

For named tabs or explicit number, date and boolean columns, use
[`lazydb workbook`](workbook.md) with reviewed local files.

## Try it offline

```sh
printf '%s\n' '{"id":"0007","amount":12345678901234567890,"note":"=1+2"}' \
  '{"id":"0008","amount":12.3400,"note":null}' |
  lazydb render --input jsonl --xlsx sales.xlsx --json
```

The [export receipt](receipts.md) includes these fields. Upstream completeness
is unknown for JSON Lines.

```json
{"row_count":2,"truncated":false,"files":["sales.xlsx"]}
```

Open `sales.xlsx`. The first row stays visible as you scroll and has filters.
In the first data row, `0007` keeps its zeros, the amount keeps all 20 digits
and the note reads `=1+2`. The shaded blank below the note represents NULL.

The same command accepts a JSON array of objects or a positional query result
by default. For CSV, supply a header and use `--input csv`.

```sh
printf '%s\n' '[{"id":"0009","name":"Belém"}]' | lazydb render --xlsx names.xlsx
printf '%s\n' 'id,name' '0010,Porto' | lazydb render --input csv --xlsx cities.xlsx
```

## Save several files from one query

```sh
lazydb --demo report --csv orders.csv --html orders.html --xlsx orders.xlsx \
  --limit 3 --json <<'SQL'
SELECT id, status, total FROM orders ORDER BY id DESC;
SQL
```

The receipt includes these fields.

```json
{"row_count":3,"truncated":true,"files":["orders.csv","orders.html","orders.xlsx"]}
```

Each file receives the same rows in the same order. Omit `--limit` for all
rows. The count excludes the header, which is present even for zero rows.
Check `truncated` before sharing the result. A positive limit with more rows
available or an upstream JSON result marked incomplete names the sheet
`Results (truncated)`. Otherwise it is named `Results`. The optional `--title`
applies to HTML and [PDF](pdf.md).

## Values and limits

- Each non-NULL value and column name is a literal text cell. This preserves
  duplicate labels, identifiers and exact decimal text. URLs and formula-like
  strings remain text. Convert specific trusted columns to numbers in a copy
  before doing arithmetic. Import separate CSV files as text in spreadsheets.
- SQL and JSON nulls are shaded blank cells. Empty strings are unshaded text
  cells. CSV input carries text only. SpreadsheetML uses
  [escaped strings](https://learn.microsoft.com/en-us/openspecs/office_standards/ms-oi29500/d34ae755-c53f-4a44-a363-c6dd3ee018a4)
  for control characters and literal escape sequences such as `_x0041_`.
  Some readers expose these escapes directly.
- The writer streams one sheet with no shared string table. It enforces
  [Excel's worksheet limits](https://support.microsoft.com/en-us/excel/excel-specifications-and-limits)
  of 1,048,575 data rows plus the header, 16,384 columns and 253 line feeds
  per cell. It counts up to 32,767 UTF-16 code units per cell, including
  headers. Invalid UTF-8 and overflows fail the export. For larger results
  use CSV alone or split the query into ordered ranges. The
  [offline input limits](render.md#contract-for-scripts) still apply.
- Use distinct paths on disk. Existing files and symbolic links are protected.
  On Unix the requested mode is `0600`. Workbooks are unencrypted. Wait for
  success before using any files. A failed or canceled export removes the
  files it created in that run, including any companion CSV and HTML files.

# Render data without a database

If your agent, script or API client already has rows, pass them to `lazydb render`.
It reads stdin or `--file PATH` without opening a keyring or connecting to a
database. Only `--client` reads the local configuration for a theme preview.
Input cells are data, including text that looks like SQL.

```sh
printf '%s\n' '[{"city":"Belém","orders":2},{"city":"Porto","orders":1}]' |
  lazydb render --format table
```

```text
city  │ orders
──────┼───────
Belém │      2
Porto │      1

2 rows
```

Use [column masking](masking.md) to redact selected fields in terminal, JSON and file output.
Add a [result contract](result-contracts.md) with `--contract FILE` to check
the masked rows before displaying or exporting them.

## Browse the rows in a terminal

For [large local CSV, JSON Lines, JSON or Parquet files](paged-render.md),
add `--paged` to `--interactive --file PATH`. This mode validates records
as you browse. The full-input limits and validation below apply to ordinary
`render`.

Pipe data into a keyboard and mouse grid or open a file directly. The
viewer checks the complete input and applies the limit and masks before
you can view, search or copy cells.

```sh
printf '%s\n' '{"id":"001","city":"Belém","client":"Example"}' \
  '{"id":"002","city":"Porto","client":"Sample"}' |
  lazydb render --input jsonl --mask client --interactive

lazydb render --input csv --file sales.csv --interactive
```

| Action | Keys |
| --- | --- |
| Select a cell | Arrow keys, **h j k l** or click |
| Browse records | **PgUp**, **PgDn**, **g** for first, **G** for last or mouse wheel |
| [Inspect a loaded cell](cell-view.md) | **i** opens the viewer, **/** searches and **Esc** returns |
| [Compare records](records.md) | **Enter**, then **← →** for rows, **↑ ↓** for lines, **/** to find a field and **Enter** or **Esc** to return |
| Find text in cells | **/**, type a term, **Enter** to search, **n** or **N** to cycle, **Esc** to clear |
| Pin or unpin a column | **P** on the selected column |
| Copy the selected value | **y** |
| Exit | **q** in the grid or record, **Ctrl+C** anywhere |

Search ignores case and follows the original row and column order, even
when a column is pinned. Masked cells contain only the replacement or NULL.
Use `LAZYDB_MOUSE=0` to leave selection to your terminal.

Interactive mode shows all supplied rows by default, within the input
limits below. A positive `--limit` can reduce this further. Check the
**truncated** warning before assuming all rows are present. The viewer
requires terminal output and a controlling terminal for keyboard input
when stdin carries data. Use a separate invocation for JSON output or
file exports. Scripts can keep using the existing non-interactive defaults.

## Produce files from the same input

For a [paginated report](pdf.md), use `--pdf FILE` alone or alongside the
other file destinations. The same `--title` applies to PDF and HTML.

```sh
printf '%s\n' '{"id":"0007","total":12.50}' '{"id":"0008","total":null}' |
  lazydb render --input jsonl --csv sales.csv --html sales.html --title Sales --json
```

This writes two new [report files](reports.md). Stdout contains only the
[export receipt](receipts.md). Here `metadata.completeness` is `unknown`
because JSON Lines carries no upstream flag. Existing paths are protected.
Treat reports as private data. Import raw CSV fields as text in spreadsheets.
Add `--report-theme FILE` to [customize the HTML](report-themes.md) offline.
Use `--client NAME --html FILE` to [preview a client theme](report-themes.md#preview-two-clients-offline)
on supplied rows. No profile is selected. Apply any masks explicitly.

For [`--require-complete`](receipts.md#require-a-complete-export), supply
positional JSON with `"truncated":false` and a file destination. Missing
or true truncation flags and any rows dropped locally cause the export
to fail and discard its files.

## Choose the input shape

- **JSON** (default) accepts a nonempty array of flat objects. The first
  object sets the order. Later objects must have the same keys in any order.
  JSON strings, numbers and booleans become text. Numbers keep their original
  spelling. JSON null stays distinct from empty text and the string `"NULL"`.
- **JSON** also accepts the positional `query --json` envelope. Supply
  `columns` and `rows`, with optional `row_count` and `truncated`. Use this
  form for duplicate labels, an empty result or incomplete upstream data.
  A [budgeted query](query-budget.md) also includes `budget`,
  `estimated_tokens` and `limited_by`. Render preserves the truncation
  flag and drops the size metadata when reformatting the result.
- **JSON Lines** (`--input jsonl`) takes one flat object per nonblank line.
- **CSV** (`--input csv`) uses a header row and a comma delimiter. All fields
  are text, including empty fields and literal `\N`. Use JSON to carry NULLs.

```sh
lazydb --demo query 'SELECT id, total FROM orders ORDER BY id' --limit 2 --json |
  lazydb render --html first-orders.html --json
lazydb render --input csv --file sales.csv --format table
```

The first command preserves the upstream truncation flag in the receipt and
HTML. Here `metadata.input_truncated` is true and `metadata.output_truncated`
is false. All supplied rows were written, but more rows existed upstream.

## Contract for scripts

Inspect `lazydb --help --json` under `render`. With no file destinations, the
default is a table on a terminal or positional JSON on redirected stdout.
Use `--format table` or `--json` to make the choice explicit. Tables default
to 200 rows. JSON and file outputs include the full input unless you pass a
positive `--limit`. A lower limit never clears an existing truncation flag.

The complete UTF-8 input is validated before writing, even with `--limit`.
The maximum is 16 MiB, 100,000 rows, 256 columns, 500,000 data cells and
256 bytes per column label. Use the streaming `report` command for larger
queries against a database. Exit codes are 0 for success, 2 for bad input
or flags and 1 for runtime failures. With `--json`, errors go to stderr as
a JSON object and stdout stays empty.

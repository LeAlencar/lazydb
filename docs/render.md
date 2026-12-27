# Render data without a database

If your agent, script or API client already has rows, pass them to `lazydb render`.
It reads stdin or `--file PATH` without loading profiles, opening a keyring or
connecting to a database. Input cells are data, including text that looks like SQL.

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

## Produce files from the same input

```sh
printf '%s\n' '{"id":"0007","total":12.50}' '{"id":"0008","total":null}' |
  lazydb render --input jsonl --csv sales.csv --html sales.html --title Sales --json
```

This writes two new [report files](reports.md). Stdout contains only the
receipt with `row_count`, `truncated` and `files`. Existing paths are protected.
Treat reports as private data. Import raw CSV fields as text in spreadsheets.

## Choose the input shape

- **JSON** (default) accepts a nonempty array of flat objects. The first
  object sets the order. Later objects must have the same keys in any order.
  JSON strings, numbers and booleans become text. Numbers keep their original
  spelling. JSON null stays distinct from empty text and the string `"NULL"`.
- **JSON** also accepts the positional `query --json` envelope. Supply
  `columns` and `rows`, with optional `row_count` and `truncated`. Use this
  form for duplicate labels, an empty result or incomplete upstream data.
- **JSON Lines** (`--input jsonl`) takes one flat object per nonblank line.
- **CSV** (`--input csv`) uses a header row and a comma delimiter. All fields
  are text, including empty fields and literal `\N`. Use JSON to carry NULLs.

```sh
lazydb --demo query 'SELECT id, total FROM orders ORDER BY id' --limit 2 --json |
  lazydb render --html first-orders.html --json
lazydb render --input csv --file sales.csv --format table
```

The first command preserves the upstream truncation flag in the receipt and
HTML. Check it before presenting the result as complete.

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

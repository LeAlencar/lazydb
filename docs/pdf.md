# Create a paginated PDF report

Use `--pdf FILE` with [render](render.md) for rows you already have or
[report](reports.md) for a read-only query. Choose new paths in an existing
directory. These examples use distinct filenames.

```sh
printf '%s\n' '[{"city":"Belém","name":"Ana"},{"city":"Porto","name":null}]' |
  lazydb render --mask name --pdf cities.pdf --title 'Cities' --json
```

Open `cities.pdf`. The name column shows `[REDACTED]` and `SQL NULL`.
[Masking](masking.md) applies before PDF layout and to every companion file.
Review column labels and the title separately. Both remain visible.

```sh
lazydb --demo report --csv orders.csv --pdf orders.pdf \
  --title 'Latest orders' --limit 3 --json <<'SQL'
SELECT id, status, total FROM orders ORDER BY id DESC;
SQL
```

The [export receipt](receipts.md) includes these fields.

```json
{"row_count":3,"truncated":true,"files":["orders.csv","orders.pdf"]}
```

The PDF and CSV come from one query. Every page gives the row and column
counts and page number. A **Truncated** warning appears on every page if
more rows were available beyond `--limit` or the input JSON was already
marked incomplete. Empty results still show column headers. The default
title is `Query results`. A custom title also applies to any HTML output.

## Reading the table

- Each landscape A4 page repeats the title and headers. Wider tables split
  into groups of up to six columns. Use the column ranges and row numbers
  to match values across groups, which can paginate independently.
- Long text wraps. A `+` after a row number means the row continues from a
  previous page. Empty text leaves a blank cell. Nulls have a muted
  `SQL NULL` label.
- Rendering works offline with embedded Go Mono, including Latin, Greek and
  Cyrillic letters. Text runs left to right without complex script shaping.
  Missing glyphs, non-BMP characters and controls appear as Unicode codes,
  for example `[U+6771]`. LF and CRLF start new lines. Use a companion CSV
  for exact text and whitespace.

## Limits and privacy

The PDF writer holds formatted pages in memory until the last batch.
It accepts up to 1,000 pages, 256 columns and 65,536 UTF-8 bytes per cell,
label or title. The title must fit two lines and each column label six
lines after wrapping. Invalid UTF-8 or exceeding a limit fails the export.
Use shorter labels, select fewer rows or columns, or export CSV alone for
larger results. The [render input limits](render.md#contract-for-scripts)
also apply offline.

Files are unencrypted. Existing paths are protected and lazydb requests
mode `0600` on Unix. Use a private directory and wait for success before
sharing. Failure or cancellation removes all new files from that run.

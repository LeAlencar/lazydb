# Stream reports to Apache Parquet

Use `--parquet FILE` with [report](reports.md), a [saved report](report-templates.md)
or [render](render.md). Pick a new path in an existing directory.

```sh
lazydb --demo report --parquet orders.parquet --limit 3 --json <<'SQL'
SELECT id, status, total FROM orders ORDER BY id DESC;
SQL
```

The [export receipt](receipts.md) includes these fields.

```json
{"row_count":3,"truncated":true,"files":["orders.parquet"]}
```

Omit `--limit` to stream the entire result. Add `--csv`, `--html` or `--xlsx`
with distinct paths to share one query. [Masks](masking.md) apply to every
file before writing. Check the receipt for truncation, also stored as the
file metadata key `lazydb.truncated`. Existing files and symlinks are protected.
Files are unencrypted and request mode `0600` on Unix. Wait for success.
Failure or cancellation removes the new files from that run.

## Read existing rows

```sh
printf '%s\n' '{"id":"0007","amount":12345678901234567890.3400}' \
  '{"id":"0008","amount":null}' |
  lazydb render --input jsonl --parquet sales.parquet --json
```

For example, in DuckDB, choose the target precision explicitly.

```sql
SELECT id, CAST(amount AS DECIMAL(24,4)) AS amount
FROM read_parquet('sales.parquet');
```

## Schema

Each result column becomes one optional field, preserving order and case.

| Input | Parquet field |
| --- | --- |
| Text, numbers, dates, booleans and other formatted SQL values | UTF-8 `STRING` with the exact text supplied by lazydb's query reader |
| Live binary cells, including SQLite BLOB, PostgreSQL hex bytea, MySQL and MariaDB binary types, SQL Server varbinary and Oracle RAW | Unannotated `BYTE_ARRAY` with the original bytes |
| JSON, JSON Lines and CSV | UTF-8 `STRING` under the [render rules](render.md#choose-the-input-shape), including literal hex strings and original JSON number spelling |
| Masked, empty or entirely NULL columns | UTF-8 `STRING`, with `[REDACTED]` for masked non-NULL cells |
| SQL NULL or JSON null | Absent value, distinct from empty text, empty bytes and literal `NULL` |

The writer never parses a decimal as a float. It cannot restore precision
already lost to a database cast or driver. Use a live report for binary data.
Offline inputs carry no binary type information. CSV fields are always text.

Use distinct column aliases, including when compared without regard to case.
Blank labels, NUL in a label, invalid UTF-8 text, PostgreSQL escape-format
bytea and a mix of binary and text in one column fail the export. A column
can begin with any number of NULLs before its first binary value.

## Bounds and verification

- At most 256 columns with labels up to 256 bytes each.
- Each uncompressed group holds up to 16,384 rows and has a 4 MiB input
  budget, counting the post-mask text representation plus five bytes per
  cell. A single row over budget fails. Driver buffers and the current
  query batch, including the largest row, are separate from this budget.
- The footer has at most 32,768 column chunks (groups × columns). Split
  larger reports into ordered ranges. The [offline limits](render.md#contract-for-scripts)
  still apply to `render`.

On Linux amd64 with Go 1.27.5, Parquet added about 352 KiB to the stripped
CGO-disabled executable. The optional Linux check below uses DuckDB to
verify exact values and NULLs, one million generated rows across 62 groups
and a 128 MiB peak RSS budget for the exporter. It uses temporary files
and the built-in demo. Allow about 160 MiB of free space.

```sh
make build
uv run --with duckdb python scripts/check-parquet.py
```

# Compare a query across two saved connections

Use `lazydb diff query` to run the same reviewed, read-only SQL on two
environments. Supply two distinct, exact saved names and the column or
columns that identify a row. Check the names and production settings in
the summary. This CLI command runs without a confirmation prompt.

```sh
lazydb diff query --from staging --to production --key tenant --key id \
  --mask email --limit 100 -f customers.sql --json
```

**The reads are independent.** Lazydb closes the first connection before
opening the second. Changes between reads, replication lag, or different
permissions can explain a difference. For a reproducible comparison,
choose a fixed cutoff in the query and a stable, unique `ORDER BY`.
Use [offline diff](diff.md) for results you already collected or
[schema diff](schema-diff.md) for table definitions.

## Try it locally

This Linux example needs `lazydb` and the SQLite CLI. It creates two disposable
databases with different column orders and an isolated configuration. The
production flag here labels a local fixture.

```sh
(
  set -eu
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  export XDG_CONFIG_HOME="$work/config"
  unset LAZYDB_AUDIT_DIR LAZYDB_DSN
  sqlite3 -init /dev/null "$work/a.db" <<'SQL'
CREATE TABLE items(id INTEGER PRIMARY KEY, qty INT, owner TEXT);
INSERT INTO items VALUES (1, NULL, 'Ada'), (2, 5, 'Lin'), (4, 9, 'Jo');
SQL
  sqlite3 -init /dev/null "$work/b.db" <<'SQL'
CREATE TABLE items(owner TEXT, qty INT, id INTEGER PRIMARY KEY);
INSERT INTO items VALUES ('Ada', 0, 1), ('Kai', 7, 3), ('Jo', 9, 4);
SQL
  lazydb connections add staging --sqlite "$work/a.db"
  lazydb connections add production --sqlite "$work/b.db" --production
  printf '%s\n' 'SELECT * FROM items ORDER BY id' > "$work/items.sql"
  lazydb diff query --from staging --to production --key id --mask owner \
    -f "$work/items.sql" --format table
  lazydb diff query --from staging --to production --key id --mask owner \
    --limit 2 --json < "$work/items.sql"
)
```

The table reports one change (item 1 goes from NULL to zero), one removal,
one insertion and one unchanged row. The JSON run stops at two rows per
side. It still finds the change to item 1. Items 2 and 3 are **unmatched**
because the opposite read was truncated. Item 4 lies outside both samples.

## Choose the inputs

- Use `connections --json` for saved names. The command never selects the
  active profile, expands client aliases or falls back to `LAZYDB_DSN`.
  Both profiles use their configured connection methods, including SSH.
- Supply one UTF-8 query up to 64 KiB via `--file` (`-f`) or piped stdin.
  Review the SQL for both engines and use restricted accounts. Lazydb
  checks for one SELECT or VALUES query, optionally with a read-only WITH
  clause. Each driver's [read-only restrictions](../README.md#read-only-query-limits) still apply.
  The default 15-second `--timeout` covers resolution, both reads and comparison.
- Both results need identical, unique, case-sensitive column labels.
  Repeat `--key` for a composite key. Duplicates within either sample fail
  with the side and row numbers. Keys and values compare as exact text or
  SQL NULL. NULL matches NULL and differs from empty text and the text
  `"NULL"`. Different drivers can format the same underlying value differently.
- `--limit` caps rows **per side** from 1 to 500, default 200. A lookahead
  detects more rows. Each side allows 256 columns, 256 bytes per label and
  4 MiB of labels and cell text before masking. Exceeding a size budget
  fails the comparison. Limits in the SQL itself restrict what lazydb can see.

## Read and protect the result

The terminal shows counts before the differences. A pipe defaults to JSON.
Use `--format table` or `--json` to choose. Run `lazydb help diff query --json`
for the schema. In addition to the [offline diff fields](diff.md#consume-json),
`from` and `to` contain the saved name (`connection`), driver, production flag
and returned row count. `limit` and `max_bytes` apply to each input.
`read_timing` explains the order. Rows and zero-based indexes follow the
`from` column order.

Check `truncated` even when no differences are shown. If `after_truncated`
is true, a key missing from `to` goes into `unmatched_before`. If
`before_truncated` is true, a key missing from `from` goes into
`unmatched_after`. The table marks these rows with a question mark.
All observed differences are returned, up to twice the per-side limit.
There is no further output cap, so `output_truncated` is false.

Use [`--mask`](masking.md) for any sensitive columns, including keys.
Comparison uses the original values in memory. Both outputs replace
selected non-NULL values with `[REDACTED]` and preserve NULLs. Masking
still reveals which fields changed. `masked_columns` lists the zero-based
indexes. An unmatched selector fails even for empty results. As with
other direct SQL, named report mask rules do not apply. Treat output
as private and select only needed columns.

Exit status is 0 for a completed comparison, including differences or
truncation, 2 for usage or comparison input errors and 1 for runtime
failures. If either read fails or is cancelled, stdout stays empty. Check
stderr for a diagnostic without SQL, row values or connection details.

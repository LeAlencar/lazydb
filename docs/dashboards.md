# Build a standalone dashboard

Use `dashboard` to combine [named reports](report-templates.md) in one
printable HTML file. Each section runs its own read-only query on the
explicit target. **Queries can see different points in time.** The page
contains no JavaScript or remote assets.

## Try it with the demo

Run these commands with `lazydb` on your PATH in a fresh directory. This
example uses an isolated Linux configuration directory and demo data.

```sh
(
set -eu
XDG_CONFIG_HOME="$(mktemp -d)"
export XDG_CONFIG_HOME
reports="$(dirname "$(lazydb config path --format table)")/reports"
mkdir -p "$reports"
cat > "$reports/count.sql" <<'SQL'
SELECT COUNT(*) AS orders FROM orders WHERE total >= {{minimum:int}}
SQL
cat > "$reports/totals.sql" <<'SQL'
SELECT status, SUM(total) AS amount FROM orders
WHERE total >= {{minimum:int}} GROUP BY status ORDER BY status
SQL
cat > "$reports/details.sql" <<'SQL'
SELECT id, status, total FROM orders WHERE total >= {{minimum:int}} ORDER BY id
SQL
cat > layout.json <<'JSON'
{
  "title": "Order overview",
  "sections": [
    {"name":"Order count","report":"count","metric":true,"limit":1},
    {"name":"Value by status","report":"totals","limit":10,
     "chart":{"kind":"bar","x":"status","y":"amount","unit":"USD"}},
    {"name":"First orders","report":"details","limit":2,"mask":["id"]}
  ]
}
JSON
lazydb --demo dashboard -f layout.json --param minimum=0 --html orders.html --json
)
```

Open `orders.html` locally. Tab through the section links and press Enter
to jump to a heading. Focus a table to scroll it with the keyboard. Every
chart includes a table with the full masked data. Print from the browser.

## Layout and parameters

Use a regular UTF-8 JSON file up to 64 KiB, with unique lowercase keys,
no nulls and no unknown fields. Supply a title and 1–12 sections. Headings
take up to 256 bytes. Each section requires a unique `name`, a saved
`report` name and a `limit` from 1 to 500. Each section can also set these fields.

- `mask` takes an array of [column masks](masking.md). Matching ignores
  case. Each section adds these to any [required profile masks](masking.md#require-masks-on-a-saved-profile)
  before plotting or displaying any value.
- `chart` draws a [line or bar chart](charts.md) with exact `x` and `y`
  names and an optional `unit`. Use `{"kind":"auto"}` to skip ambiguous inputs.
- `"metric":true` highlights a one-cell table. Use limit 1 and a report
  returning exactly one column and one row. Omit `chart` for metrics.

A section with neither chart nor metric displays a table. Project only
the columns needed. The full masked rows are in the HTML, even for charts.
Live results are capped at 256 columns, 256 bytes per column name and
4 MiB of masked text per section.

Choose one of `--conn NAME`, `--sqlite FILE`, `--dsn URL` or `--demo`.
An ambient `LAZYDB_DSN` alone cannot select a target. Keep credentials in
a saved profile. Supply each required parameter once with `--param NAME=VALUE`.
A shared name must have the same type across reports. All definitions
and bindings are checked before opening a connection. The driver binds
values separately from SQL. One `--timeout` covers connection and all
sections together, defaulting to 15 seconds.

## Completeness and failure

The JSON receipt lists `files`, `complete`, `shared_snapshot` (false) and
ordered `sections`. Each entry contains `name`, `report`, `limit`,
`row_count`, `complete` and `truncated`. Truncation succeeds with exit 0.
In this example the last table has more rows available, so both its own
and the overall `complete` flags are false. Empty tables can be complete.
Counts and completeness refer to each query's returned rows.

Invalid flags, layouts and bindings exit 2. Runtime failures exit 1.
A failing query, mask, explicit plot, metric, write or cancellation stops
the run and discards the new output. Existing destinations are protected.
Wait for success before reading the file. With `--json`, errors go to
stderr without a receipt. Receipts omit queries, parameters and row data.
Use only public-facing text for section names and the title.

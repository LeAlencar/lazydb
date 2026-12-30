# Package several saved reports for one client

Use `report package` for an ordered set of [saved reports](report-templates.md)
on one explicit target. Each section contributes a complete CSV and a panel
in the standalone HTML overview. The local ZIP also contains a SHA-256
inventory. Lazydb never sends the package or opens a browser.

**Each section is an independent read.** The overview and CSV for one
section use the same masked rows. Different sections can see different
points in time, even if they name the same report. There is no shared
snapshot. Use a stable reporting source when totals must reconcile.

## Try three demo reports

This Linux shell example uses an isolated configuration, built-in demo
data and a fresh private directory. It prints the directory at the end.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  export XDG_CONFIG_HOME="$work"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR
  cd "$work"
  mkdir -p lazydb/reports
  cat > lazydb/reports/count.sql <<'SQL'
SELECT COUNT(*) AS orders FROM orders WHERE total >= {{minimum:int}}
SQL
  cat > lazydb/reports/status.sql <<'SQL'
SELECT status, SUM(total) AS amount FROM orders
WHERE total >= {{minimum:int}} GROUP BY status ORDER BY status
SQL
  cat > lazydb/reports/detail.sql <<'SQL'
SELECT id, customer_id, total FROM orders
WHERE total >= {{minimum:int}} ORDER BY id
SQL
  cat > package.json <<'JSON'
{
  "version": 1,
  "title": "Order review",
  "sections": [
    {"id":"volume","name":"Order count","report":"count","limit":1,"metric":true},
    {"id":"value","name":"Sales by status","report":"status","limit":10,
     "chart":{"kind":"bar","x":"status","y":"amount","unit":"USD"}},
    {"id":"orders","name":"Order details","report":"detail","limit":10,
     "mask":["customer_id"]}
  ]
}
JSON
  cat > theme.json <<'JSON'
{"version":1,"brand":"Harbor & Pine","primary":"#183943","accent":"#0d8273",
 "footer":"Prepared for internal review"}
JSON
  set -- --demo report package -f package.json --param minimum=0 \
    --report-theme theme.json --zip orders.zip
  lazydb "$@" --dry-run --format table
  lazydb "$@" --json > receipt.json
  unzip -p orders.zip inventory.json
  printf 'Review the package and keep the receipt private in %s\n' "$work"
)
```

Expect a KPI of seven orders, a chart of three statuses and seven detail
rows. The third CSV masks column index 1. Use `--param minimum=1000`
in a fresh run to see a zero KPI and two complete empty tables. Lower
the third limit to 2 with `minimum=0` to see the entire delivery fail.

## Plan and validate

- Supply exactly one of `--conn NAME` (including a client alias), `--demo`,
  `--sqlite FILE` or `--dsn URL`. Prefer a saved profile for credentials.
  Sections cannot supply a profile, DSN, SQL text or path. A report name
  such as `other/sales` is invalid.
- Use a regular UTF-8 JSON layout up to 64 KiB. Use version 1, a title
  and 1–12 sections. Keys are lowercase and unique. Unknown fields and
  nulls fail. Use public text for titles, IDs, chart units and labels.
- Each section needs a unique `id` following saved report naming rules
  (case-insensitive uniqueness), a unique display `name`, a saved
  `report` and a `limit` from 1 to 500. Headings allow up to 256 bytes.
  Use a table by default, `"metric":true` for one row and one column
  with limit 1, or a [chart](charts.md) with `line`, `bar` or `auto`.
  Auto can skip an ambiguous chart. The masked table remains available.
- Supply each shared typed `--param NAME=VALUE` once. Types must agree
  across templates. An optional section `mask` array adds labels to the
  [required masks](masking.md) for that profile and report. Every mask
  must match, including on empty tables.
- The layout title heads the overview. The selected client's
  [report theme](report-themes.md) supplies branding and display formats.
  An explicit `--report-theme FILE` replaces it. HTML formats never
  change CSV values. The page embeds its styles and any validated PNG.
- `--dry-run` checks the layout, saved definitions, typed bindings, explicit
  theme and ZIP path syntax offline. It lists the section order, views,
  caps, local mask counts and deferred checks. It never resolves profiles
  or credentials, runs queries, checks the destination or writes an audit
  event. Use `lazydb help report package --json` for flags and schemas.

## Review the local package

Use a trusted private directory supporting hard links, without symbolic
links or parent traversal, and a new ZIP name. One `--timeout` covers the
connection, reads and packaging (default 15 seconds). Each section allows
256 columns, 256 bytes per label and 4 MiB of masked text. The encoded
overview is limited to 32 MiB. Every section must be complete within its
limit. SQL filters and SQL limits define the result.

Wait for exit 0, then check `verified`, `complete`, `shared_snapshot:false`,
the ZIP size and SHA-256 on the private stdout receipt. Inspect the archive
before sharing it.

- `overview.html` works offline, with links to each panel, keyboard
  navigation, printable tables and any requested KPI or chart.
- `section-01.csv`, `section-02.csv` and subsequent files follow layout
  order. Import them as text to avoid evaluating spreadsheet formulas.
- `inventory.json` records the public section IDs and headings, row counts,
  completeness, limits, zero-based masked columns and sizes and SHA-256
  digests of the CSVs and overview. Check labels, values and branding.
  The ZIP is unencrypted. Hashes do not authenticate the author.

Invalid inputs exit 2. A query, mask, metric, explicit chart, truncation,
write or verification failure exits 1. Lazydb verifies the closed staged
ZIP against the bytes written before publishing its final name. Failure
or cancellation rolls back files created by the run, preserving replacements.
After a forced exit check for a leftover `.lazydb-package-*.zip` and
reconcile any final ZIP with its private receipt. Remove only confirmed
leftovers. A new attempt reads fresh data.

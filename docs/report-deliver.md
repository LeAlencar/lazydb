# Prepare a verified report ZIP

Use `report deliver` to run one [saved report](report-templates.md) on an
explicit target and package its complete result locally. Lazydb writes one
new ZIP and prints a **private receipt**. It never uploads or sends files.
For several clients, use [batch deliver](batch-deliver.md). For existing
exports, see [report bundle](report-bundle.md).

## Try a synthetic monthly delivery

This Linux shell example uses an isolated configuration, a small saved
template and the built-in demo database. It leaves the ZIP and receipt in
the new directory printed at the end.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  export XDG_CONFIG_HOME="$work"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR
  mkdir -p "$work/lazydb/reports"
  cat > "$work/lazydb/reports/sales.sql" <<'SQL'
WITH sales(month, sku, amount, email) AS (VALUES
  ('2026-01', 'A', '10.10', 'a@example.invalid'),
  ('2026-01', 'B',  '9.90', 'b@example.invalid'),
  ('2026-02', 'A', '15.10', 'a@example.invalid'),
  ('2026-02', 'C',  '8.90', 'c@example.invalid')
)
SELECT sku, amount, email FROM sales
WHERE month = {{month:month}}
ORDER BY sku
SQL
  set -- --demo report deliver sales --param month=2026-02 \
    --output-format csv --output-format html --zip "$work/sales.zip" \
    --mask email --require-mask 2 --period month --key sku --value amount
  lazydb "$@" --dry-run --format table
  lazydb "$@" --json > "$work/receipt.json"
  unzip -p "$work/sales.zip" summary.txt
  printf 'Review the ZIP and keep the receipt private in %s\n' "$work"
)
```

Both documents contain the same two February rows with masked email.
The summary reports one addition, one removal and one changed key.
The amount rises from 20 to 24, a 20% increase. Omit `--period month
--key sku --value amount` for a single read without a comparison.

## Select the report and files

- Choose exactly one target with `--conn NAME` (including a client alias),
  `--demo`, `--sqlite FILE` or `--dsn URL`, even when planning. The active
  profile and `LAZYDB_DSN` cannot select a target implicitly. Prefer a saved
  profile to keep credentials out of command arguments. Supply each typed
  `--param NAME=VALUE` once.
- Repeat `--output-format` once per document from `csv`, `html`, `pdf`,
  `xlsx` and `parquet`. Use a fresh `.zip` name in a trusted existing
  local directory without links or parent traversal. Explicit report
  paths, presets, charts and separate manifests are excluded.
- [Required profile masks](masking.md) always apply. Add `--mask LABEL`
  or `--mask-suggested` to hide more columns. Each named mask must match,
  even on an empty result. Repeat `--require-mask INDEX` to check specific
  zero-based positions independently. This check never adds a mask.
- For HTML the [client theme](report-themes.md) applies unless replaced
  by `--report-theme FILE`. A nonempty `--title` overrides the title for
  HTML or PDF. Use [`--contract FILE`](result-contracts.md) to validate
  the current masked export, including ordered labels and row bounds.
  [Delivery quality rules](delivery-quality.md) can also block a ZIP on
  absolute row counts or a percentage change from retained history.
- `--dry-run` checks local inputs and typed bindings offline. It lists the
  formats and deferred checks without touching the destination, resolving
  profiles or credentials, running SQL or writing an audit event.

## Optional previous-period comparison

Supply the current value through `--param` as usual. Name that parameter
with `--period` and give at least one `--key` and numeric `--value`.
The baseline is the previous calendar day for a `date` marker or the
previous calendar month for a `month` marker. All other bindings stay
fixed. Repeat `--key` for a composite key or `--value` for more measures.
Selections must be distinct, unmasked, exact labels. Duplicate keys,
ambiguous labels and nonnumeric measures fail delivery.

**This adds one independent read.** Lazydb reads the previous period first
and uses the current read for both comparison and export. Data can change
between reads. The reads and packaging share `--timeout` (default 15s).
[Comparison rules](report-compare.md) apply, including exact decimal
totals, NULLs, empty periods and undefined percentages. Only current rows
go into the documents. Counts and totals in the summary can reveal
individual amounts in small groups.

Without comparison, the export streams all rows by default. With comparison
each period must fit within 200 rows by default, 500 at most, 256 columns,
256 bytes per label and 4 MiB of labels and cell text before masking.
Use `--limit N` to set the row cap. **Any truncation fails delivery**,
including truncation of the previous period. SQL filters and SQL limits
still define the query result.

## Review the exact CSV and HTML before publication

For a synthetic trial, replace the second `lazydb` invocation in the
monthly example above with the following command in a private terminal.

```sh
lazydb "$@" --review --timeout 3m --json > "$work/receipt.json"
```

[`report preview`](report-preview.md) samples a separate query.
`report deliver --review` prepares the complete delivery once, including
any requested period comparison. It checks the manifest, builds a private
ZIP and verifies its bytes before showing the prompt. It accepts CSV, HTML
or both and requires at least one masked column. Use `--require-mask` for
each position you expect. A missing position or incomplete result fails
before the prompt. Add `--dry-run` to check the arguments offline.

Keep stdin and stderr attached to your terminal. Stdout remains the private
receipt. The review identifies the target, report, row count, completeness,
mask count, first 32 zero-based mask positions, document names, sizes and
digests. It shows up to 1,024 bytes of each document as escaped text,
starting at the CSV header and the HTML table header when found within
the first MiB. No browser starts or external assets load. A partial excerpt
cannot establish that all sensitive fields are masked. Protect scrollback
and review the whole archive before sharing it.

Type the displayed `publish` phrase with its fresh code and press Enter.
The same timeout covers the reads, inspection and publication. Lazydb
rechecks the staged file's identity, modification time, size and SHA-256,
then creates the requested ZIP name with a hard link in the same local
directory. It never overwrites an existing destination or repeats a query
after confirmation. Use a filesystem that supports hard links.

Enter alone, an incorrect answer, Ctrl+C or timeout discards staging.
After a forced stop, check the private destination directory for
`.lazydb-review-*.zip` and `.lazydb-*` report or manifest files from
this run. Reconcile any final ZIP with its private receipt before retrying.
Remove only your own confirmed leftovers. Staging cannot be resumed.
A retry needs a new destination and a fresh review of newly read data.

## Check the receipt before sharing

Wait for exit 0. With `--format json` or `--json`, check `verified`,
`row_count`, `metadata.masked_columns` and the ZIP's `zip`, `size_bytes`
and `sha256`. The optional `comparison` holds counts and exact totals,
and `read_timing` explains the extra read. Use `--format table` for a
human-readable receipt. Run `lazydb help report deliver --json` for the
result and error schemas.

The ZIP contains only `report.<format>` documents, `summary.txt` and
`inventory.json`. The public inventory records sizes and SHA-256 digests
of the uncompressed documents and summary. Lazydb checks the temporary
[manifest](report-verify.md) against its in-memory export record, compares
the exact document bytes copied into the archive against those hashes
and checks the closed ZIP against the compressed stream. Generated
metadata omits SQL, parameter values, local paths and the private receipt.
Review the actual data, labels and branding. The archive is unencrypted
and the hashes provide no signature. Import CSV as text to avoid evaluating
formulas.

Invalid arguments exit 2. Runtime failures exit 1, including an existing
destination (`export_conflict`), a partial export (`export_incomplete`)
or a missing required position (`export_unverified`). JSON diagnostics
go to stderr. Lazydb requests mode 0600 on Unix and removes its own
temporary files and failed ZIP on cancellation or error. It preserves
replacements. After a forced exit or a cleanup failure, check the private
directory for leftover files before retrying.

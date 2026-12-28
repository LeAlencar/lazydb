# Compare two periods of a saved report

Use `report compare` to see how a customer's sales changed without printing
individual rows. Pick a [saved report](report-templates.md), one explicit
profile, a key that identifies the same item in both periods and a numeric
field to total.

```sh
lazydb report describe sales --json
lazydb --conn shop report compare sales --period month \
  --before 2026-01 --after 2026-02 --param customer=7 \
  --key sku --value amount --json
```

**The reads are independent.** Lazydb runs the same reviewed SQL twice on
the selected profile, first with `--before`, then with `--after`. Changes
between reads can affect the result. Use a restricted account, fixed cutoffs
and a stable, unique `ORDER BY`. Both reads share one timeout (default 15s).
The command creates no report files.

## Try it locally

This Linux example uses a temporary configuration and synthetic sales.
The saved profile points to the built-in demo database. Its
[required mask](masking.md#require-masks-on-a-saved-profile) hides the
customer column. The command adds a mask for the note.

```sh
(
  set -eu
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  export XDG_CONFIG_HOME="$work" SHOP_URL=demo:
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR
  mkdir -p "$work/lazydb/reports"
  cat > "$work/lazydb/config.json" <<'JSON'
{"connections":[{"name":"shop","env":"SHOP_URL","required_report_masks":{"sales":["customer"]}}]}
JSON
  cat > "$work/lazydb/reports/sales.sql" <<'SQL'
WITH sales(month, customer, sku, amount, note) AS (VALUES
  ('2026-01',7,'A','10.10','first'),
  ('2026-01',7,'B', '9.90','second'),
  ('2026-02',7,'A','15.10','third'),
  ('2026-02',7,'C', '8.90','fourth'),
  ('2026-02',8,'A','99.00','other customer')
)
SELECT sku, amount, customer, note
FROM sales
WHERE month = {{month:month}} AND customer = {{customer:int}}
ORDER BY sku
SQL
  set -- --conn shop report compare sales --period month \
    --before 2026-01 --after 2026-02 --param customer=7 \
    --key sku --value amount --mask note
  lazydb "$@" --format table
  lazydb "$@" --json
)
```

The terminal shows the overall change, including newly added and removed
items. Both totals include all items in their respective periods.

```text
Report "sales" · "shop" · sqlite · production=false · period "month" · key ["sku"]
Independent reads use --before first and --after second. Data can change between reads.
Before 2 rows · after 2 rows · limit 200 per period
1 added · 1 removed · 1 changed · 0 unchanged
Masked columns (zero-based) [2 3] · required by profile [2]
Value  │ Before │ After │ Change │ Abs change │ Change % │ NULLs B/A │ Undefined
───────┼────────┼───────┼────────┼────────────┼──────────┼───────────┼──────────
amount │     20 │    24 │      4 │          4 │       20 │       0/0 │ —
```

A pipe defaults to JSON. Run `lazydb help report compare --json` for the
[output schema](command-help.md). Here is the same result, formatted for reading.

```json
{
  "report": "sales", "connection": "shop", "production": false, "driver": "sqlite",
  "period": "month", "key": ["sku"], "limit": 200, "max_bytes": 4194304,
  "masked_columns": [2, 3], "profile_masked_columns": [2],
  "read_timing": "Independent reads use --before first and --after second. Data can change between reads.",
  "before_row_count": 2, "after_row_count": 2,
  "before_truncated": false, "after_truncated": false, "truncated": false,
  "added_count": 1, "removed_count": 1, "changed_count": 1, "unchanged_count": 0,
  "unmatched_before_count": 0, "unmatched_after_count": 0,
  "totals": [{
    "column": "amount", "before": "20", "after": "24",
    "before_nulls": 0, "after_nulls": 0,
    "difference": "4", "absolute_difference": "4", "percentage_change": "20"
  }]
}
```

## Choose inputs

- `--conn` requires a saved name or explicit [client alias](clients.md).
  The result identifies the resolved profile and its production flag.
  The active profile and `LAZYDB_DSN` cannot select a target implicitly.
- `--period` names one `month` or `date` marker. Supply two distinct values
  in `YYYY-MM` or `YYYY-MM-DD` format. Supply each remaining parameter once
  with `--param`. Both sets of values are validated before connection and
  bound separately from the SQL. Keep secrets out of command arguments.
- Repeat `--key` for a composite key and `--value` for more numeric columns.
  Each selection must match one unique, case-sensitive label, with no overlap.
  The two reads must return the same columns in the same order.
- Profile masks and `--mask` apply together, ignoring case and surrounding
  whitespace. An unmatched mask or a masked key or value fails the command
  even for an empty result. `masked_columns` lists all excluded indexes
  in the original result, starting at zero. `profile_masked_columns` lists
  the required subset. Only selected columns contribute to the comparison.
  Output omits SQL, bound arguments, key values and rows. Counts and totals
  can still reveal individual amounts in small groups.

## Read partial results and unknown values

- `--limit` bounds each read from 1 to 500 rows, default 200. A lookahead
  detects additional rows. Each read allows 256 columns, 256 bytes per
  label and 4 MiB of labels and cell text before masking. The database
  can still scan more data. Limits in the SQL restrict what lazydb can see.
- [Keyed diff](diff.md) compares keys and selected fields as exact text or
  SQL NULL. NULL matches NULL and differs from empty text. A different
  spelling such as `1.0` versus `1` counts as a change even when the totals
  agree. Duplicate keys in either sample fail with the side and row numbers.
- **Check `truncated` first.** Counts cover only observed rows. A key found
  only before counts as removed if the after read is complete. Otherwise
  it contributes to `unmatched_before_count`. The reverse applies to additions
  and `unmatched_after_count`. Matched rows still count as changed or unchanged.
- A truncated read, an empty period or any NULL in a field makes that
  side's field total unknown. Both differences and the percentage are then
  unavailable. JSON uses `null` and reports `undefined_reason` as `truncated`,
  `empty_period` or `null_values`. The terminal uses a dash and shows observed
  NULL counts in before/after order.
- `difference` is after minus before. `absolute_difference` is its magnitude.
  `percentage_change` is 100 times the difference divided by the before total.
  A zero baseline leaves both differences available and gives a null
  percentage with `undefined_reason` set to `zero_baseline`.
  Arithmetic uses the [exact decimal rules](stats.md#choose-the-summary).
  Recurring percentages are reduced fractions such as `100/3`. Empty text
  and other nonnumeric values in selected fields fail the comparison.

A successful comparison returns 0 even for partial inputs or differences.
Usage and comparison input errors return 2. Runtime failures return 1.
If a read fails or is cancelled, stdout stays empty. With `--json`, check
stderr for a [structured diagnostic](errors.md).

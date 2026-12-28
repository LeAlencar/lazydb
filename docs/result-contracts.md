# Check a result before delivery

Pass `--contract FILE` to `report`, `report run` or `render` to require a
particular shape and check the values that reach the output. Supply the
file on each invocation. The command uses its usual result or receipt on
success.

## Try it offline

Run these commands in a fresh directory with lazydb on PATH.

```sh
cat > orders.json <<'JSON'
{
  "version": 1,
  "columns": [
    {"label": "id",     "types": ["integer"], "nullable": false},
    {"label": "status", "types": ["text"],    "nullable": true}
  ],
  "min_rows": 1,
  "max_rows": 10
}
JSON

lazydb --demo report 'SELECT id, status FROM orders ORDER BY id' \
  --contract orders.json --csv orders.csv --html orders.html --json

printf '%s\n' '[{"id":"007","status":null},{"id":"008","status":""}]' |
  lazydb render --contract orders.json --json
```

The `render` command preserves the leading zeros, the null and the empty
string. Try a failing input next.

```sh
printf '%s\n' '[{"id":"bad","status":"pending"}]' |
  lazydb render --contract orders.json --csv rejected.csv --json
```

The command exits with status 1, leaves stdout empty, removes the new
`rejected.csv` and reports the first violation on stderr.

```json
{"error":{"action":"correct_input","code":"invalid_input","contract":{"rule":"type","ordinal":1,"row":1},"message":"result contract failed type at row 1, column 1"}}
```

For a [saved report](report-templates.md) named `orders` returning the same
columns, use `lazydb --conn staging report run orders --contract orders.json --csv fresh.csv --json`.
Presets and `--output-dir` work too. On either report command, `--dry-run`
checks `contract_syntax` offline and lists `result_contract` as deferred.
The live result is needed to check the rules.

## Version 1

Use a regular local UTF-8 JSON file up to 64 KiB. The file itself cannot
be a symlink. A URL or `-` cannot supply a contract. Use the exact keys
above. Unknown, repeated or null fields are invalid.

- `version` must be the integer 1. `columns` is a nonempty array. Every
  entry requires a string `label`, a nonempty array of distinct `types`
  and a boolean `nullable`.
- The column count, order and labels must match exactly, including case,
  whitespace and Unicode spelling. A repeated label requires one rule per
  occurrence, in order. Each occurrence can have different rules. Use the
  positional JSON envelope or CSV for duplicate labels in `render`.
- SQL NULL and JSON null pass only with `nullable: true`. They skip type
  checks. Empty text, the string `"NULL"` and every CSV field (including
  `\N`) are non-null. Empty text passes only if `text` is allowed.
- Optional `min_rows` and `max_rows` are inclusive nonnegative integers
  counting data rows. The default minimum is zero. Omit the maximum for
  no upper bound. A maximum of zero requires an empty result. The minimum
  cannot exceed the maximum. Headers are checked even with zero rows.

A non-null cell must match **at least one** listed type. For example,
`["integer","boolean"]` accepts either spelling. The checks use the cell
representation from the driver or [offline reader](render.md), with no
trimming, rounding or conversion. A JSON number and a JSON string with
the same spelling pass the same checks. A database declaration alone
cannot guarantee a match.

| Type | Accepted values |
| --- | --- |
| `text` | Any non-binary UTF-8 text, including numeric strings and empty text |
| `integer` | Optional `+` or `-`, then one or more ASCII digits. Leading zeros and arbitrarily long integers pass |
| `number` | The integer spelling, optionally followed by a decimal point and one or more digits, then an optional `e` or `E` exponent with optional sign and one or more digits. No magnitude check, NaN, infinity or grouping separators |
| `boolean` | Exactly `true` or `false`. Drivers returning `t`, `f`, `1` or `0` need an explicit SQL projection for this rule |
| `date` | A valid calendar date in `YYYY-MM-DD` form, years 0000 through 9999 |
| `binary` | Only cells the database driver marks as binary, even when the bytes look like text. These cells match no other type. Offline JSON and CSV have no binary marker |

## Masks, limits and failures

[All masks](masking.md) apply first. Required profile masks, preset masks,
`--mask` and `--mask-suggested` still combine and cover duplicate labels.
Allow `text` for a masked column because a non-null cell becomes
`[REDACTED]`. Nulls keep their nullability checks. A contract cannot
inspect the hidden value.

**Bounds apply to the rows delivered.** Rows omitted by a local limit,
including chart or terminal table defaults, are outside the contract.
`max_rows` fails the run on the first excess row.
`render` still checks the full input format before applying the local
limit. A passing contract can have a [receipt](receipts.md) with
`truncated: true` or unknown upstream completeness. Inspect the receipt
separately before claiming the result is complete.

The file writer checks each masked batch once for all destinations. The
validator keeps no previous rows and adds no query. Ordinary `render` and
charts retain their existing input limits. Validation finishes before
displaying a table, JSON, chart or interactive grid. The on-demand
`--paged` viewer and the metadata-only `--suggest-masks` review exclude
`--contract`.

An invalid contract or flag exits with status 2. A result violation exits
with status 1 and produces no success receipt. Wait for success before
using any file. The usual [report cleanup](reports.md#file-handling)
closes and attempts to remove every file created by this run, including
files with earlier batches already written. Existing files stay protected.

For automation, read `error.contract` with `--json`. All positions start at 1.

| `rule` | Meaning of `ordinal` |
| --- | --- |
| `column_count` | First missing or extra column |
| `label` | First mismatched column |
| `type`, `nullable` | Offending column. `row` gives the data row across all batches |
| `min_rows`, `max_rows` | First missing or excess data row |

The violation includes no SQL, parameters, paths, labels or cell values.
See `lazydb --help --json` under `contract` and `lazydb help report run --json`
for discovery and the error schema.

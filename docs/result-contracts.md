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
above. Unknown, repeated or null fields are invalid. These file rules and
the column and row checks below also apply to version 2.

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

## Version 2

Set `"version": 2` to add any of the following checks. Version 1 files
still work unchanged and reject the new fields.

### Try an invoice check offline

In a fresh directory, run the following example. Each invoice number
must be unique within its branch. The due date must fall on or after
the issue date. The two date columns deliberately share a label.

```sh
cat > invoices.json <<'JSON'
{
  "version": 2,
  "columns": [
    {"label":"branch",  "types":["text"],    "nullable":false},
    {"label":"invoice", "types":["integer"], "nullable":false},
    {"label":"status",  "types":["text"],    "nullable":false, "allowed":["open","paid"]},
    {"label":"amount",  "types":["number"],  "nullable":false, "min":"0", "max":"9007199254740993.01"},
    {"label":"date",    "types":["date"],    "nullable":false},
    {"label":"date",    "types":["date"],    "nullable":true}
  ],
  "comparisons": [{"left":5, "op":"<=", "right":6}],
  "unique": [[1,2]]
}
JSON

lazydb render --contract invoices.json --json <<'JSON'
{"columns":["branch","invoice","status","amount","date","date"],"rows":[
  ["A","001","open",9007199254740993.01,"2026-01-02","2026-02-02"],
  ["B",1,"paid",0,"2026-01-02",null]
]}
JSON
```

Change `"B"` to `"A"` in the second row and rerun the render command.
It exits 1 with `{"rule":"unique","ordinal":1,"row":2}` in
`error.contract`. Use `text` for invoice numbers if leading zeros
distinguish them.

### Define the rules

- **Allowed values** go in a column's `allowed` array. Supply one or more
  distinct JSON strings matching the column type, including for numbers
  and booleans. For example, `["0","1"]` restricts an integer flag.
- **Inclusive ranges** use `min`, `max` or both on numeric columns. Each
  bound accepts a JSON number or a string matching the `number` grammar.
  Quote long decimals to preserve them in tools that round JSON numbers.
  The minimum cannot exceed the maximum.
- **Same-row comparisons** go in the top-level `comparisons` array.
  Use distinct one-based column positions for `left` and `right`, with
  `op` set to `=`, `!=`, `<`, `<=`, `>` or `>=`. Both sides must have
  the same type or both be numeric. Supply each comparison once.
- **Unique keys** go in the top-level `unique` array. Each key lists one
  or more distinct one-based column positions. For example, `[[1],[2,3]]`
  checks column 1 alone and the pair of columns 2 and 3 independently.
  Reordering a key counts as repeating it. The first repeated tuple
  fails, even across batches.

Omit unused arrays. Every supplied rule must pass. Column positions
refer to the ordered `columns` array, so repeated labels are unambiguous.
A column used by these rules must declare a single non-binary type or
only numeric types (`integer`, `number` or both). Other columns can still
use the full set of version 1 types.

Numbers compare by exact decimal value for all four rules. For example,
`+001`, `1.0` and `10e-1` are equal in a `number` column. Signed zeros are
equal. The output keeps its original spelling. Text, dates and booleans
compare by UTF-8 bytes, so text is case-sensitive, dates sort in calendar
order and `false` precedes `true`.

A permitted NULL skips the column's value checks, any comparison involving
that cell and any unique key containing it. All other rules on the row
still apply. Require `nullable: false` on each component for a mandatory
key. An empty result passes these four checks. Set `min_rows` to require data.

## Masks, limits and failures

[All masks](masking.md) apply first. Required profile masks, preset masks,
`--mask` and `--mask-suggested` still combine and cover duplicate labels.
Allow `text` for a masked column because a non-null cell becomes
`[REDACTED]`. Nulls keep their nullability checks. A contract cannot
inspect the hidden value. For example, masking a unique text column
makes two non-null values duplicates because both become `[REDACTED]`.

**Bounds apply to the rows delivered.** Rows omitted by a local limit,
including chart or terminal table defaults, are outside the contract.
`max_rows` fails the run on the first excess row.
`render` still checks the full input format before applying the local
limit. A passing contract can have a [receipt](receipts.md) with
`truncated: true` or unknown upstream completeness. Inspect the receipt
separately before claiming the result is complete.

The file writer checks each masked batch once for all destinations. Only
unique keys retain data across batches. Each run keeps an in-memory index
of up to **250,000 keys and 16 MiB of encoded key data** across all rules,
plus map overhead and a scratch buffer for one key. Each non-null tuple
counts once per rule. Each component stores its byte length and exact text
or normalized number. No temporary files or extra queries are needed.
Exceeding either bound fails with `unique_limit` without evicting keys.
Numeric cells used by version 2 rules are limited to 64 KiB each
(`number_limit`). Type-only checks retain the version 1 behavior.

Ordinary `render` and charts retain their existing input limits.
Validation finishes before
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
| `allowed`, `range`, `number_limit` | Offending column and `row` |
| `comparison` | Left column and `row` |
| `unique`, `unique_limit` | First column of the key and `row` where the duplicate or limit was detected |
| `min_rows`, `max_rows` | First missing or excess data row |

The violation includes no SQL, parameters, paths, labels or cell values.
See `lazydb --help --json` under `contract` and `lazydb help report run --json`
for discovery and the error schema.

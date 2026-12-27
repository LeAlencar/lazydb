# Summarize columns

Use `lazydb stats` to check a result before opening a wide table. Run the
same calculation for a terminal and a script with these sample amounts.

```sh
rows='[{"amount":"12.50"},{"amount":-3.25},{"amount":null},{"amount":""},{"amount":"n/a"}]'
printf '%s\n' "$rows" | lazydb stats --column amount --format table
printf '%s\n' "$rows" | lazydb stats --column amount --metrics null_count,sum,mean --json
```

```text
Column │ rows │ null │ empty │ invalid │ numeric │   min │  max │  sum │  mean
───────┼──────┼──────┼───────┼─────────┼─────────┼───────┼──────┼──────┼──────
amount │    5 │    1 │     1 │       1 │       2 │ -3.25 │ 12.5 │ 9.25 │ 4.625
5 rows · complete
```

```json
{"row_count":5,"truncated":false,"columns":[{"name":"amount","metrics":{"mean":"4.625","null_count":1,"sum":"9.25"}}]}
```

## Profile a grid column

In `lazydb --demo`, move right three times in **Data** to select `status`.
Press **Ctrl+K**, type `stats` and choose **Column profile** with **Enter**.
The seven orders have three distinct values. Four are `"paid"`. For a SQL
result, press **Ctrl+O** to browse before opening the same command.
The number beside the column name identifies its original position, even
after [reordering columns](columns.md) or selecting a duplicate label.

The profile reads the current table page or up to 1,000 loaded SQL rows
without running a query. **Partial** updates as [batches arrive](progressive.md).
**Truncated** means more rows exist beyond this sample. Even on the last
page, the counts cover just that page. **Ctrl+X** cancels a running query
and discards its partial profile.

- **NULL**, **Empty** and **Binary** count missing values, zero-length text
  and cells marked as binary by the driver. Binary cells contribute only
  to the sample size and binary count.
- **Distinct** counts all different text spellings in the sample, including
  empty text and long values. **Distribution** quotes the first ten distinct
  spellings up to 128 bytes each. **Other** counts remaining occurrences.
- **Numeric** follows the [same decimal rules as stats](#choose-the-summary).
  **Text** counts other nonempty strings (the CLI's `invalid_count`).
  Min, max, sum and mean appear when at least one value is numeric.

Use **↑/↓**, **j/k**, **Page Up/Down** or **Home/End** to scroll. **Esc**,
**Enter** or **q** returns to the same cell and leaves your SQL draft intact.

## Choose the source

`stats` reads stdin or `--file PATH` offline, even with `LAZYDB_DSN` set.
It validates the entire input using the [render formats and limits](render.md#choose-the-input-shape).
JSON is the default. Use `--input jsonl` for JSON Lines or `--input csv` for CSV.
Use a positional JSON result such as `{"columns":["amount"],"rows":[]}` or
a header-only CSV for zero rows. CSV fields are always text.

```sh
lazydb --demo query 'SELECT total FROM orders ORDER BY id' --limit 2 --json |
  lazydb stats --metrics sum,mean --json
lazydb --demo stats query 'SELECT status FROM orders ORDER BY id' \
  --metrics distribution --format table
```

The first example summarizes two rows and reports `"truncated":true`.
`stats query` streams one read-only SQL statement from an argument, stdin
or `--file` in bounded [report](reports.md) batches. It keeps only the
accumulators between batches. Both commands summarize all supplied rows
by default. Set a positive `--limit` to summarize a prefix. Check
`truncated` for either an upstream flag or additional rows past the limit.

## Choose the summary

Repeat `--column` for exact, case-sensitive labels in the desired order.
The default is all columns. Give duplicate labels unique SQL aliases.
Pass [`--mask`](masking.md) directly to `stats` to omit matching columns
before any calculation, even when selected. A missing label fails the
command. The outer `row_count` always counts the rows examined.

Choose comma-separated `--metrics` or repeat the flag. Defaults include
everything below except `distribution`.

| Metric | Meaning |
| --- | --- |
| `row_count` | All rows examined, including NULLs |
| `null_count`, `empty_count` | SQL or JSON nulls and zero-length text, counted separately |
| `numeric_count`, `invalid_count` | Valid numbers and other nonempty text, including literal `NULL` and booleans |
| `min`, `max`, `sum`, `mean` | Numeric values only. Each returns null when there are none |
| `distribution` | Exact counts by text spelling for the first ten distinct non-NULL values up to 128 bytes each, including empty text. `other_count` counts all remaining occurrences, including longer values |

Numbers use ASCII decimal text up to 256 bytes with an optional sign,
decimal point and optional `e` or `E` exponent with an optional sign and
one to three digits. Whitespace, grouping separators and out-of-range
spellings count as invalid. Arithmetic is exact for the supplied text.
JSON returns numeric aggregates as decimal strings, with a reduced
fraction such as `1/3` for a recurring mean. Source rounding still applies.

Distribution buckets expose values in first-seen order. Use `ORDER BY`
for reproducible live results. Spellings such as `1.0` and `1` stay
separate even though they compare equally for arithmetic.

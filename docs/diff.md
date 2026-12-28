# Compare two offline results by key

Use `lazydb diff BEFORE AFTER --key COLUMN` when an agent or script has
already collected both results. Supply two files, or use `-` for one side
on stdin. The command reads no connection settings, credentials or database.

To run the same SQL on two saved connections, use [`diff query`](query-diff.md).
If both results are still in the SQL browser, [compare them in the current tab](compare-results.md) with **F11**.

```sh
printf '%s\n' '[{"id":1,"qty":null},{"id":2,"qty":3}]' > before.json
printf '%s\n' '[{"qty":"","id":1},{"qty":5,"id":3}]' |
  lazydb diff before.json - --key id --format table
```

```text
Change   │ id (key) │ qty
─────────┼──────────┼──────────
changed  │ "1"      │ NULL → ""
removed  │ "2"      │ "3"
inserted │ "3"      │ "5"
1 changed · 1 removed · 1 inserted · 0 unchanged
```

The table puts key columns first, quotes text and shows changed cells as
`before → after`. The default output is a table on a terminal and JSON on a
pipe. Use `--format table` or `--json` to choose explicitly.

## Choose columns and input format

```sh
lazydb diff old.csv new.csv --input csv --key tenant --key id --json
lazydb diff old.jsonl new.jsonl --input jsonl --key id --interactive
```

- Both sides use the same [render input format](render.md). JSON (default)
  accepts a positional `query --json` result or an array of flat objects.
  Use `{"columns":["id","qty"],"rows":[]}` for an empty result. JSON Lines
  accepts one flat object per line. CSV requires a header and treats all
  fields as text.
- Supply the same unique, case-sensitive column names on each side. Row
  and column order can differ. Repeat `--key` for each part of a composite
  key. A duplicate key on either side stops the comparison and reports
  the side and one-based row numbers without echoing values.
- Keys and values compare as exact text or NULL. JSON numbers and booleans
  become text, with number spelling preserved. A NULL key matches another
  NULL. Empty text, the text `"NULL"` and JSON `null` are distinct.
- Each side is limited to 16 MiB of UTF-8, 100,000 rows, 256 columns,
  500,000 data cells and 256 bytes per column label. Both inputs are
  validated before any output, even with `--limit`.

## Browse in a terminal

Add `--interactive` for keyboard navigation. Use the arrow keys or
`h j k l` to move, Page Up and Page Down to page, Home and End to jump,
and Enter to toggle the full row. In [record view](records.md), use ← and →
to compare rows, ↑ and ↓ to scroll lines and `/` to find a field.
Press `q` or Esc to quit. This mode needs terminal output and a controlling
terminal for keys when stdin carries data. It cannot be combined with JSON.

## Consume JSON

Inspect `lazydb --help --json` under `diff`. The first example with
`--json` produces the following object.

```json
{
  "columns": ["id", "qty"],
  "key": ["id"],
  "changed": [
    {"before": ["1", null], "after": ["1", ""], "changed_columns": [1]}
  ],
  "removed": [["2", "3"]],
  "inserted": [["3", "5"]],
  "unmatched_before": [],
  "unmatched_after": [],
  "unchanged_count": 0,
  "row_count": 3,
  "total_rows": 3,
  "before_truncated": false,
  "after_truncated": false,
  "output_truncated": false,
  "truncated": false
}
```

Every row uses the original `BEFORE` column order. `changed_columns` holds
zero-based indexes into `columns`. Equal rows contribute to `unchanged_count`
and are omitted. Treat output as private because it includes full rows.

**Check `truncated` before drawing conclusions.** It is true if either input
was marked truncated or the output limit hid rows. When `after_truncated`
is true, a missing key goes in `unmatched_before` (table label `before only ?`)
because removal is uncertain. When `before_truncated` is true, the reverse
goes in `unmatched_after` (`after only ?`). Keys present on both sides still
compare normally. Only the positional JSON format carries upstream truncation.

Tables default to 200 differences. JSON and interactive views include all
differences by default. A positive `--limit` applies across `changed`,
`removed`, `inserted`, `unmatched_before` and `unmatched_after` in that order.
Each group keeps input order, using `BEFORE` order for changed rows.
`row_count` counts returned differences including unmatched rows.
`total_rows` counts them before the output limit. The table summary counts
shown differences and reports any truncation.

Exit status is 0 for a successful comparison, including when differences
exist, 2 for usage or input errors and 1 for runtime failures. With `--json`,
input errors produce a JSON error on stderr and leave stdout empty.

# Check an export receipt

Use `--json` when [report](reports.md), [report run](report-templates.md) or
[render](render.md) writes files. The [MCP run_report tool](mcp-reports.md)
returns the same fields in structured content. Check for a successful exit or
tool result before using the receipt. A failed export has no success receipt.
Inspect `file_receipt` in `lazydb --help --json` for the metadata fields.

```sh
lazydb --demo report --csv sample.csv --html sample.html \
  --limit 2 --mask customer_id --json <<'SQL'
SELECT id, customer_id, total FROM orders ORDER BY id
SQL
```

```json
{
  "row_count": 2,
  "truncated": true,
  "files": ["sample.csv", "sample.html"],
  "metadata": {
    "scope": "query_result",
    "completeness": "incomplete",
    "limit": 2,
    "output_truncated": true,
    "masked_columns": [1]
  }
}
```

`row_count` counts data rows in **each** file. `files` lists the output paths
on the CLI and generated filenames on MCP. All files share the same rows,
order and masks. `truncated` remains true whenever either the producer or
lazydb reports omitted rows. A false value alone can leave completeness unknown.

## Interpret metadata

| Field | Meaning |
| --- | --- |
| `scope` | `query_result` covers the rows returned by the executed statement, including its filters and any SQL row limit. `supplied_rows` covers the input to `render`. |
| `completeness` | `complete` means the query was exhausted or the producer declared a complete input, and lazydb omitted no rows. `incomplete` means rows are known to be missing. `unknown` means all supplied rows were written but the producer gave no truncation flag. |
| `limit` | Row cap per file, including an explicit `--limit`, the [chart default](charts.md) or the MCP policy's `max_rows`. Zero means no row cap. |
| `max_bytes` | Present for MCP reports. The policy caps total encoded bytes across all files. Exceeding it fails the run. |
| `input_truncated` | Present only for a positional JSON input that explicitly sets `truncated`. Preserves both true and false. |
| `output_truncated` | True when the local cap excluded a row. An exact fit leaves this false, even if `input_truncated` is true. Both flags can be true. |
| `masked_columns` | Sorted zero-based indexes of output columns matched by the applied mask. An empty array means no mask. Duplicate labels can match several positions. Repeated selectors never repeat an index. |

The live reader checks for an extra row. It makes no claim about other rows
in the database. Offline, lazydb relies on the producer's declaration.
CSV, JSON Lines, arrays of objects and positional results without `truncated`
carry no such declaration. A matching `row_count` verifies only the number
of rows supplied. If the caller needs a complete result, treat unknown or
missing metadata as insufficient evidence.

[Masking](masking.md) replaces every selected non-NULL cell, including empty
text. A matched column is listed even for zero rows or all NULLs. The receipt
confirms the mask for this export only. It cannot detect secrets in other
columns, headers, titles or filenames. The metadata includes no original
labels, selectors, SQL, parameters, row values or paths.

## Automate a check

This example requires a complete query result with only its second column
masked. It also rejects receipts from older versions that lack metadata.
Use new filenames for each run.

```sh
set -eu
receipt=$(lazydb --demo report --mask customer_id --csv reviewed.csv --json <<'SQL'
SELECT id, customer_id, total FROM orders ORDER BY id
SQL
)
printf '%s\n' "$receipt" | jq -e '
  .metadata.scope == "query_result" and
  .metadata.completeness == "complete" and
  .metadata.masked_columns == [1]'
```

To check for additional loss when converting a partial result, inspect both
flags. The upstream sample below is already truncated. The local limit fits
exactly, so every supplied row reaches the file.

```sh
printf '%s\n' '{"columns":["n"],"rows":[[1]],"truncated":true}' |
  lazydb render --limit 1 --csv supplied.csv --json |
  jq -e '.metadata.input_truncated == true and .metadata.output_truncated == false'
```

Without file destinations, `render --json` still returns the positional row
format. The separate [workbook](workbook.md) and [dashboard](dashboards.md)
commands have their own receipts.

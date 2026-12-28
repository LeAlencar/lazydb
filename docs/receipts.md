# Check an export receipt

Use `--json` when [report](reports.md), [report run](report-templates.md) or
[render](render.md) writes files. The MCP tools [`run_report`](mcp-reports.md)
and [`propose_export`](mcp-sql-export.md) return the same fields in structured
content. Check for a successful exit or tool result before using the receipt.
A failed export has no success receipt.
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

## Require a complete export

Add `--require-complete` to a file export with `report`, `report run`,
[`batch report`](batch-reports.md) or [`render`](render.md). Only
`metadata.completeness` of `complete` passes. Without the flag you can
still export a sample or input of unknown completeness.

An SQL `LIMIT` defines the query result. The export cap `--limit` applies
to that result. An exact fit and an empty result both pass. Even one extra
row beyond the cap fails the export. The default cap for a [chart](charts.md)
also applies to every file in that export.

Try the same two-row query twice in a Unix shell. The first run exits with
status 1 and discards both files. The second can reuse the paths and succeeds.

```sh
dir=$(mktemp -d)
sql='SELECT id, total FROM orders ORDER BY id LIMIT 2'
lazydb --demo report "$sql" --require-complete --limit 1 \
  --csv "$dir/orders.csv" --html "$dir/orders.html" --json
lazydb --demo report "$sql" --require-complete --limit 2 \
  --csv "$dir/orders.csv" --html "$dir/orders.html" --json
```

Offline, `render` needs positional JSON whose producer declares
`"truncated":false`. A matching row count alone leaves completeness
unknown. CSV, JSON Lines and arrays of objects cannot make this declaration.
Use a producer you trust.

With `--json`, check [`error.code`](errors.md) on stderr for
`export_incomplete` (upstream or local truncation) or `export_unverified`
(unknown completeness). A rejected export leaves stdout empty and never
adds or prunes [saved receipts](report-history.md). A batch still prints
its result on stdout with `error_code` per failed target and retains
successful targets. Wait for completion before using any files. The
usual [cleanup limits](#interrupted-reports) apply.

The flag requires file destinations. For a report `--dry-run`,
`completeness` appears in the deferred checks. Only a live run reads rows.

## Interrupted reports

Report paths are reserved before the query starts. A CSV can already contain
valid rows when the connection drops. A failed stream produces no receipt,
even if it reached the requested limit while waiting for the extra row.
Use the receipt or the strict export error to distinguish truncation
from an interrupted stream.

- **CLI.** Require exit status 0 and a complete receipt on stdout. For a
  streaming failure, `report --json` and `report run --json` exit with 1,
  leave stdout empty and write an [error object](errors.md) to stderr.
  Check `error.code` and `error.action`. Respect `cancelled` and review the
  deadline for `timeout`. A recognized connection loss reports
  `connection_failed`. An unclassified failure can report `operation_failed`.
  Streaming file reports withhold driver messages and hints because they
  can quote values from masked columns.
- **MCP.** Require a successful export result with `structuredContent`.
  A tool failure has `isError: true` and `_meta.error`, with no receipt.
  A cancelled client or closed transport may receive no response. The
  [policy](mcp-policy.md#set-an-expiry-and-execution-limits) is checked at
  admission and before releasing the result. Expiry also cancels in-flight
  work. If authorization fails before receipt acceptance, the server
  discards the new files. A later denial blocks delivery and leaves an
  already committed export available for operator review.
  A cached call receives `permission_denied`. Start a new authorized session
  to resume. Editing the policy file does not revoke a running session,
  though exports with `request_id` also check the live policy.
  Use a [report grant](mcp-report-grants.md) for revocable access to one
  reviewed export. Query grants cannot run reports.

On failure during export, lazydb closes all outputs and attempts to remove
the entire new set once the driver returns. Existing files and replacements
are preserved. A forced process exit or a filesystem error can leave partial
files. Check the output directory privately before retrying.

**Stdout cannot be rolled back.** The CLI closes completed files before
printing the receipt. A broken pipe can leave a receipt prefix on stdout and
complete files on disk. Likewise, losing an MCP response after the server
accepted the receipt can leave files behind. Treat a missing or partial
receipt as an unknown outcome. Reconcile the files before running again
with new destinations. A retry executes a new query. If the MCP request
included `request_id`, [look up the receipt](mcp-export-recovery.md)
with `recover_only: true` before considering a new export.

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

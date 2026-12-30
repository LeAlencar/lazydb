# CLI and MCP error codes

In JSON mode the CLI writes one error object to stderr and leaves stdout for
results. The exit status is 0 for success, 1 for runtime failure or 2 for
invalid usage. A code can occur with either failure status. For example, a
missing profile exits with 2 and an unreadable profile can exit with 1.
`lazydb --help --json` lists the installed `error_codes`.

```json
{"error":{"action":"correct_input","code":"invalid_input","message":"--timeout and --limit must be positive","recovery":{"next":"correct_input"}}}
```

Branch on `code`. The suggested `action` is a fixed identifier. These fields
never include SQL, arguments, data, credentials or paths. For direct query
failures, lazydb supplies a fixed message and hint. Other CLI operations may
include sensitive display text in `message` and the PostgreSQL `hint`.

| Code | Action | When to use it |
| --- | --- | --- |
| `invalid_input` | `correct_input` | Check flags, tool arguments, limits or the single read-only statement. |
| `invalid_profile` | `check_profile` | Check the profile name, configuration, environment reference or connection URL. |
| `connection_failed` | `reconnect` | Check the endpoint and establish a new connection before continuing. |
| `timeout` | `review_timeout` | Check the work and deadline. Narrow the request if possible. |
| `cancelled` | `stop` | Respect the interruption. |
| `permission_denied` | `check_permissions` | Check authentication, database privileges or file permissions. |
| `export_conflict` | `choose_new_file` | Pick an unused destination. The existing file is preserved. |
| `export_incomplete` | `review_completeness` | [`--require-complete`](receipts.md#require-a-complete-export) detected upstream truncation or a row omitted by the export cap. Check both limits. |
| `export_unverified` | `review_completeness` | `render --require-complete` needs a trusted producer's explicit `truncated` flag in positional JSON. |
| `busy` | `retry` | A recognized lock, deadlock or serialization conflict interrupted the operation. |
| `operation_failed` | `stop` | Inspect the failure privately. The cause is uncertain. |

Only `busy` includes `"retryable":true`. It identifies contention and gives
no assurance about an earlier operation's outcome. Stop on unknown codes.
Classification uses typed errors and driver numbers. For instance, a missing
or invisible table alone cannot establish a permission denial.

## Recovery hints

Read the optional `error.recovery` on CLI stderr or `result._meta.error.recovery`
on an MCP tool failure. Its required `next` is a fixed identifier. The only
additional member is `recover_only: true` for MCP receipt lookup. The object
never echoes arguments, IDs, paths, SQL, values or error text. Lazydb takes
no action on the hint.

| `next` | What the caller can do |
| --- | --- |
| `correct_input` | Supply missing SQL or arguments, or correct the invalid input against the command or tool schema. |
| `check_profile` | Confirm the intended target and profile with the operator. |
| `check_permissions` | Stop and check access with the operator. Respect denials, approval requirements and exhausted budgets. |
| `consider_new_read` | For a read with `busy`, `timeout` or `connection_failed`, wait, review the deadline or reconnect as appropriate. Confirm that a fresh, bounded read is safe and authorized. It can consume budget and return different rows. Check for [functions with side effects](../README.md#read-only-query-limits). |
| `review_completeness` | Check the producer's truncation flag and the export cap. Keep the completeness requirement and masks. |
| `inspect_outputs` | Stop and reconcile files, receipts and any checkpoint privately. Preserve conflicting destinations. Never infer completion from a filename. |
| `inspect_batch` | Check each target's status, stage and receipt on stdout and in the [batch manifest](export-recovery.md#multi-client-batch). Keep successes, even on exit 1. Never replay the whole batch to recover missing targets. |
| `inspect_verification` | Read the completed [verification](report-verify.md) findings on stdout. Withhold the delivery. |
| `recover_receipt` | An MCP export is in progress or the server could not confirm a receipt commit. Wait for the original operation, then use only [receipt lookup](mcp-export-recovery.md) with the same tool, arguments, request ID and authorization plus `"recover_only":true`. |
| `stop` | Respect cancellation or investigate the failure privately. |

**Never automatically retry.** Always honor cancellation, even when there
are files or a batch to inspect. A missing or partial reply can follow a
completed export. If the original MCP call supplied a `request_id`, the
operator can also check `lazydb mcp receipt REQUEST_ID --json` offline.
If a lookup cannot confirm completion, stop and reconcile with the operator.
Never drop `recover_only`, invent a new ID or run SQL to find an old receipt.

Clients reading the v0.8.0 fields can ignore `recovery`. Exit codes, stream
placement, actions, retry flags and receipt formats are unchanged. Strict
schema validators should fetch [scoped help](command-help.md) from the
installed binary since older schemas reject extra keys. With an absent or
unrecognized hint, stop and inspect the existing error and any outputs.

### Try the demo

Run each command once in a Unix shell. The first two fail before returning
rows. The last two show why an export needs separate handling.

```sh
work=$(mktemp -d) || exit 1
lazydb --demo query --json </dev/null
lazydb --demo ping --timeout 1ns --json
lazydb --demo report 'SELECT id FROM orders' --limit 1 --require-complete \
  --csv "$work/orders.csv" --json
touch "$work/taken.csv"
lazydb --demo report 'SELECT 1' --csv "$work/taken.csv" --json
```

Expect `correct_input` (exit 2), then `consider_new_read`,
`review_completeness` and `inspect_outputs` (exit 1 each). The existing
file stays untouched. For a lost MCP response, try the
[two-session demo](mcp-export-recovery.md#try-it-with-synthetic-data).

## Query diagnostics

For a direct, unpaged `query`, look for `error.category` and `error.hint` on
CLI stderr or in the MCP tool result at `_meta.error`. Use the category to
explain a failure and the hint to guide a manual correction. Keep using
`code`, `action` and `retryable` for control flow. Lazydb never edits or
replays the statement in response to a diagnostic. Argument errors, paging
and operations with generated SQL can omit these fields.

For example, on a PostgreSQL profile named `sample`, try

```sh
lazydb --conn sample query --json <<'SQL'
SELECT '東京',
  missing_column
SQL
```

The driver can point to the first character of the reference on line 2.
The CLI retains the PostgreSQL SQLSTATE and replaces the server's message
and hint with fixed text.

```json
{"error":{"action":"stop","category":"missing_object","code":"operation_failed","column":3,"hint":"Check the schema, spelling and case against the visible catalog.","line":2,"message":"Object not found or not visible","position":16,"recovery":{"next":"stop"},"sqlstate":"42703"}}
```

- `position`, `line` and `column` start at 1 in the submitted statement.
  Positions and columns count Unicode code points. A line feed starts the
  next line. A position just past the final character indicates end of input.
- PostgreSQL and CockroachDB can supply a statement position. Internal
  queries, invalid offsets and invalid UTF-8 cannot establish a location.
  Other drivers can return line numbers relative to generated SQL or offsets
  with different units. Lazydb omits the coordinates in those cases.
- `syntax`, `missing_object`, `ambiguous_column` and `division_by_zero` come
  from specific driver codes. For `ambiguous_column`, qualify the column
  with the table name or alias. A `missing_object` may also be hidden from
  the active role. Check the visible catalog before changing permissions.
- Other categories include `invalid_input`, `timeout`, `permission_denied`,
  `busy`, `cancelled` and `connection_failed`. Use `lazydb help query --json`
  for the installed error schema.
- `unknown` means the driver gave no reliable distinction. For example,
  `lazydb --demo query 'SELECT missing_column FROM orders' --json` returns
  a generic SQLite failure. SQLite can use the same code for malformed SQL.
  Lazydb never infers a cause or position from message text.

In the [SQL editor](statements.md#find-a-query-error), a caret marker
points to the reported character in the original buffer. Lazydb keeps the
submitted range even when the same statement occurs twice. Press **Alt+E**
to jump there. After edits or when the submitted SQL differs from the
recorded range, coordinates refer only to the submitted statement.
Without a reliable position, the editor shows guidance and leaves the
cursor where it is.

## Small Python client

With `lazydb` on PATH, this demo handles a missing input without resubmitting it.

```python
import json
import subprocess

result = subprocess.run(
    ["lazydb", "--json", "--demo", "query"],
    input="", text=True, capture_output=True,
)
if result.returncode:
    error = json.loads(result.stderr)["error"]
    if error["code"] == "invalid_input" and error.get("recovery", {}).get("next") == "correct_input":
        print("Supply a reviewed read-only query.")
    raise SystemExit(result.returncode)
print(json.loads(result.stdout)["row_count"])
```

## MCP clients

For a failed `tools/call`, check `result.isError` and read the same fields at
`result._meta.error`. The text remains a fixed diagnostic. Successful tool
schemas and `structuredContent` are unchanged.

```json
{"isError":true,"content":[{"type":"text","text":"database operation timed out"}],"_meta":{"error":{"code":"timeout","action":"review_timeout","category":"timeout","hint":"Narrow the request or review the deadline.","recovery":{"next":"consider_new_read"}}}}
```

An in-progress tracked export returns this object in `_meta.error`.

```json
{"code":"operation_failed","action":"stop","recovery":{"next":"recover_receipt","recover_only":true}}
```

An unknown tool keeps JSON-RPC error number `-32602` and carries only
`code` and `action` in `error.data`. Startup failures before a session use
CLI stderr. A client that cancels a request or closes the transport may
receive no response.

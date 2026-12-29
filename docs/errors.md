# CLI and MCP error codes

In JSON mode the CLI writes one error object to stderr and leaves stdout for
results. The exit status is 0 for success, 1 for runtime failure or 2 for
invalid usage. A code can occur with either failure status. For example, a
missing profile exits with 2 and an unreadable profile can exit with 1.
`lazydb --help --json` lists the installed `error_codes`.

```json
{"error":{"action":"correct_input","code":"invalid_input","message":"--timeout and --limit must be positive"}}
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

Only `busy` includes `"retryable":true`. Limit retries, wait between attempts
and replay only operations you know are safe to repeat. An absent hint gives
no assurance that retrying will help. Stop on unknown codes. Classification
uses typed errors and driver numbers. For instance, a missing or invisible
table alone cannot establish a permission denial.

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
{"error":{"action":"stop","category":"missing_object","code":"operation_failed","column":3,"hint":"Check the schema, spelling and case against the visible catalog.","line":2,"message":"Object not found or not visible","position":16,"sqlstate":"42703"}}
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

With `lazydb` on PATH, this demo corrects a known bad limit once.

```python
import json
import subprocess

def query(limit):
    return subprocess.run(
        ["lazydb", "--json", "--demo", "query", "--limit", str(limit)],
        input="SELECT 1", text=True, capture_output=True,
    )

result = query(0)
if result.returncode and json.loads(result.stderr)["error"]["code"] == "invalid_input":
    result = query(1)
if result.returncode:
    raise SystemExit(result.returncode)
print(json.loads(result.stdout)["row_count"])
```

## MCP clients

For a failed `tools/call`, check `result.isError` and read the same fields at
`result._meta.error`. The text remains a fixed diagnostic. Successful tool
schemas and `structuredContent` are unchanged.

```json
{"isError":true,"content":[{"type":"text","text":"database operation timed out"}],"_meta":{"error":{"code":"timeout","action":"review_timeout","category":"timeout","hint":"Narrow the request or review the deadline."}}}
```

An unknown tool keeps JSON-RPC error number `-32602` and carries the fields
in `error.data`. Startup failures before a session use CLI stderr. A client
that cancels a request or closes the transport may receive no response.

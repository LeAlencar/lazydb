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
never include SQL, arguments, data, credentials or paths. Treat the existing
CLI `message` and PostgreSQL `hint` as potentially sensitive display text.
PostgreSQL also supplies `sqlstate` and, when available, `position`.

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
{"isError":true,"content":[{"type":"text","text":"database operation timed out"}],"_meta":{"error":{"code":"timeout","action":"review_timeout"}}}
```

An unknown tool keeps JSON-RPC error number `-32602` and carries the fields
in `error.data`. Startup failures before a session use CLI stderr. A client
that cancels a request or closes the transport may receive no response.

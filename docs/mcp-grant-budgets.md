# Limit an MCP task across sessions

Set optional totals when creating a [task grant](mcp-grants.md). Every server
using the same grant ID and local store spends the same allowance, even after
restart. Separate IDs have independent allowances, even with identical task
labels. Omit a total to leave that dimension uncapped across calls. Existing
grants retain their original behavior.

## Try two servers with the demo

In a Linux operator shell with Python 3 and lazydb on PATH, create a temporary
profile and give the task three rows. Each call can return at most two.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
export GRANT_DEMO=demo:
lazydb connections add reader --env GRANT_DEMO
lazydb grants create --conn reader --task review-42 --ttl 10m --tool query \
  --limit 2 --max-bytes 1024 --total-calls 5 --total-rows 3 --total-bytes 4096 --json
python3 - <<'PY'
import json, subprocess
grant = json.loads(subprocess.check_output(["lazydb", "grants", "list", "--json"]))["grants"][0]
for calls in (1, 2):
    with subprocess.Popen(["lazydb", "mcp", "--grant", grant["id"]],
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as server:
        def send(method, params, request_id=None):
            message = dict(jsonrpc="2.0", method=method, params=params)
            if request_id is not None:
                message["id"] = request_id
            print(json.dumps(message), file=server.stdin, flush=True)
            if request_id is not None:
                return json.loads(server.stdout.readline())["result"]
        send("initialize", dict(protocolVersion="2025-06-18", capabilities={},
                                clientInfo=dict(name="demo", version="1")), 1)
        send("notifications/initialized", {})
        for i in range(calls):
            result = send("tools/call", dict(name="query", arguments=dict(
                sql="SELECT id FROM orders ORDER BY id")), i+2)
            print(result.get("structuredContent", {}).get("row_count"), result["_meta"])
PY
lazydb grants list --format table
```

Expect two rows in the first process and one in the second. The third request
returns no rows and reports `rows_exhausted` before executing SQL. The grant
still has three calls left. Revoke the grant with `lazydb grants revoke ID`
using the printed ID.

## Accounting rules

Use positive integers for the optional totals. Per-call `--timeout`, `--limit`,
`--max-bytes`, the 1 MiB structured result ceiling and all scope, approval and
masking rules still apply.

| Setting | Charge |
| --- | --- |
| `--ttl` (required) | Wall time from creation through the original absolute expiry, including idle time, approval and restarts. Parallel calls share this clock. |
| `--total-calls` | One per admitted tool call, including pages, invalid SQL, rejected approvals, driver errors, output overruns, timeouts and cancellations after admission. Initialization, discovery, unknown tools, input schema failures and denials before reservation are free. |
| `--total-rows` | Returned query rows, exported rows once across all formats, schema names, tables or views, context changes or glossary matches. As with `--limit`, `ping`, `describe` and `join` do not spend rows. Lookahead and skipped rows are free. |
| `--total-bytes` | UTF-8 bytes of the encoded `structuredContent` once, including JSON escaping and page tokens, plus all encoded export files. Excludes duplicate text, protocol framing, metadata outside the structured result, requests, discovery and errors. |
| `--total-exports` | One per successful `run_report` or `propose_export`, even for multiple formats, truncated results or zero rows. Available only on export grants. |

[Receipt recovery](mcp-export-recovery.md) with `recover_only: true` spends
one call and the returned receipt bytes, even when the original delivery
exhausted the export or row allowance. A duplicate without this flag needs
the usual reservation. If it returns a prior receipt, the server refunds the
reserved rows and export. A failure to settle the budget blocks receipt
publication. An uncertain receipt commit after settlement retains the charge.

Before approval, provider lookup or execution, the server reserves a call,
the requested page or export row limit, the per-call byte limit and one
export when applicable. Each reservation is capped at the remaining total.
A smaller row allowance can produce a truncated success. A byte overrun
rejects the whole result and discards pending files. An in-flight request
can temporarily reserve the last available units. Other calls needing those
units are denied without spending a call.

Success is charged when the server accepts the validated result for delivery.
Unused reserves are returned. A known failure returns all output reserves,
keeping the call charge. A lost response after acceptance still counts.
Database scans, CPU, memory and temporary disk use are separate costs.
Use database resource controls and a disk quota where needed.

## Inspect remaining allowance

`grants create`, `list` and `revoke` include `budget` and `remaining` for
budgeted grants. `remaining.time_ms` is the time until expiry in whole
milliseconds. Only configured counters appear, including zeros. Status
still describes expiry and revocation. A grant can be active with no rows
left. An admitted MCP call or a budget denial returns a snapshot under
`_meta.remaining` when available. Other processes can change it immediately.

Budget denials use `_meta.error.code` of `permission_denied` with a fixed
`reason` of `calls_exhausted`, `rows_exhausted`, `bytes_exhausted`,
`exports_exhausted`, `time_exhausted` or `accounting_unavailable`.
A result larger than its remaining byte allowance can report
`bytes_exhausted` with a positive balance. Request less data if appropriate.
An overrun of the ordinary per-call cap still returns `invalid_input`.

## Store and interruptions

Use a trusted local filesystem supporting process locks and file sync.
Lazydb keeps a private checksummed `ID.usage` file beside `ID.json` in
the grant directory. The balance contains only counters and a checksum.
Each change is locked and synced before releasing the lock. A crash may
leave a reservation charged in full. A missing, unreadable or damaged
balance blocks access and listing. Revocation still works and can omit
`remaining` if the balance is unavailable.

Never restore or reset either file on an active grant. Revoke, reconcile
any interrupted exports and issue a new grant with the appropriate remaining
scope. Remove both obsolete files only after closing the sessions.

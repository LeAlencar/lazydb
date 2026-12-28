# Recover a lost MCP export receipt

Before calling [`run_report`](mcp-reports.md) or
[`propose_export`](mcp-sql-export.md), generate and save a unique
`request_id` and the exact arguments. Use the current Unix time in seconds,
a hyphen and 32 random lowercase hexadecimal digits. The JSON-RPC message
ID is separate. Omit `request_id` for the usual behavior, where every call
starts a new export and no recovery record is written.

**After losing the response, add `"recover_only": true` to the original
arguments.** Send them to the same tool under the same authorization.
This cannot start an export, even if the record is missing. A successful
reply is the original [receipt](receipts.md), including the same generated
filenames. It records what finished. It cannot tell you whether someone
later removed or changed the files.

The operator can check the outcome offline with
`lazydb mcp receipt REQUEST_ID --json` or `--format table`. The lookup
requires the same local account and configuration directory. It needs no
database, profile, approval inbox or live grant. Exit 0 means the lookup
succeeded. Check `status` before using the result.

| Status | What to do |
| --- | --- |
| `completed` | Use `receipt`. Check completeness, masks and the actual files. |
| `in_progress` | Wait and check again. The original call may still be running or awaiting approval. |
| `failed` | No success receipt was accepted and the reserved files are absent. SQL may have run. After reviewing the cause and permissions, use a fresh ID for a new export if appropriate. |
| `indeterminate` | Stop. A crash, uncertain commit or cleanup problem may have left files. Reconcile the directory privately using `file_id` as the basename. |
| `unknown` or `expired` | There is no available proof of the outcome. Check the operator account, store and files. Never infer that retrying is safe. |

A tool error, missing reply or unreadable store is never permission to
rerun SQL. Ask the operator to reconcile uncertain outcomes. Never use
partial files. After a crash an unfinished reservation stays in progress
until the original call deadline, then appears as indeterminate. No caller
can take it over. When the server cannot confirm the final receipt commit,
it preserves potentially completed files for operator review.

## Try it with synthetic data

Run this in a fresh Linux shell with Python 3 and `lazydb` on PATH.
The script discards the first reply, closes the session and recovers
through a second process. The demo database runs in memory.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
export RECEIPT_DEMO=demo:
lazydb connections add reader --env RECEIPT_DEMO
mkdir -m 700 "$XDG_CONFIG_HOME/lazydb/reports" "$XDG_CONFIG_HOME/out"
echo 'SELECT id, customer_id FROM orders ORDER BY id' > "$XDG_CONFIG_HOME/lazydb/reports/orders.sql"
python3 - <<'PY'
import json, os, pathlib, secrets, subprocess, time

out = pathlib.Path(os.environ["XDG_CONFIG_HOME"]) / "out"
def cli(*args):
    return json.loads(subprocess.check_output(["lazydb", *args, "--json"]))

grant = cli("grants", "create", "--conn", "reader", "--task", "demo",
            "--ttl", "10m", "--report", "orders", "--output-dir", str(out),
            "--output-format", "csv", "--mask", "customer_id", "--limit", "2")["grant"]["id"]
key = f"{int(time.time())}-{secrets.token_hex(16)}"

def request(**options):
    with subprocess.Popen(["lazydb", "mcp", "--grant", grant], text=True,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as server:
        def send(method, params, **fields):
            message = dict(jsonrpc="2.0", method=method, params=params, **fields)
            print(json.dumps(message), file=server.stdin, flush=True)
        send("initialize", dict(protocolVersion="2025-06-18", capabilities={},
             clientInfo=dict(name="demo", version="1")), id=1)
        assert "result" in json.loads(server.stdout.readline())
        send("notifications/initialized", {})
        send("tools/call", dict(name="run_report", arguments=dict(
             name="orders", request_id=key, **options)), id=2)
        return server.stdout.readline()

request()
state = cli("mcp", "receipt", key)
assert state["status"] == "completed"
receipt = json.loads(request(recover_only=True))["result"]["structuredContent"]
assert receipt == state["receipt"] and receipt["metadata"]["masked_columns"] == [1]
assert [p.name for p in out.iterdir()] == receipt["files"]
print(key, receipt)
cli("grants", "revoke", grant)
PY
```

Expect a single CSV, two rows and `truncated: true`. For a reviewed SQL
export use the same two fields alongside the original `sql`. Inspect
the inbox for **recover receipt only** and the request ID before approving.

## Scope, retention and trust

- Repeat the same grant ID or TOML file and public discovery connection,
  tool, profile, template, exact SQL or ordered parameters, output settings
  and approval mode. Each reviewed receipt recovery needs a fresh decision.
  Expired or revoked grants cannot recover over MCP. Tracked requests
  recheck the selected live policy, profile and template. Revoke or stop
  sessions before changing external provider values, which cannot be
  verified offline.
- A duplicate ID with matching inputs can return a finalized receipt.
  Conflicting or unfinished requests fail. Always use `recover_only` after
  a disconnect. A normal submission can create a reservation if local
  state has been lost or a different configuration directory is used.
- Keep a trusted, private local filesystem and a correct system clock.
  IDs expire 24 hours after their timestamp. The server accepts up to one
  minute of clock skew into the future. The private SQLite store at
  `mcp-exports/requests.db` beside `config.json` holds at most 256 requests
  across all profiles. New reservations prune expired records and fail
  when full. Expired IDs stay invalid after pruning. Pruning never removes
  export files. Keep a separate file retention policy.
- Records contain IDs, timing, tool, state, a fingerprint of the scope and
  inputs, and the finalized receipt. Keep them private. They omit SQL,
  parameters, credentials, paths and row values. Only receipt data is
  returned to the MCP client. This store is independent of
  [CLI report history](report-history.md) and [activity](activity.md).

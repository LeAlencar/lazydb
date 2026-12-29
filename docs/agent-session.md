# Start a temporary agent session

Use `lazydb agent session` in a trusted operator terminal to preview a
read-only [MCP task grant](mcp-grants.md). Each agent gets its own tools,
deadline and budget. The operator controls the launcher and gives the
agent only the stdio connection.

## Review the plan

Try a disposable Linux profile with the in-memory demo. Keep the same
shell for the examples below.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
export SESSION_DEMO=demo:
lazydb connections add reader --env SESSION_DEMO
lazydb agent session --conn reader --task review-42 --ttl 10m \
  --tool tables --tool describe --timeout 3s --limit 10 --max-bytes 32768 \
  --total-calls 6 --total-rows 30 --total-bytes 98304 --format table
```

Review the exact saved non-production profile, public task ID and lifetime
(`1s` to `1h`). The profile must have a [public name](connections-import.md).
Aliases, duplicate names, direct targets and fallback to `LAZYDB_DSN` are
excluded. For the demo, select the saved profile even when `--demo` works
with other commands. Use a ticket ID with 1–64 ASCII letters, digits,
underscores, dots or hyphens, starting with a letter, digit or underscore.

| Setting | Default | Scope |
| --- | --- | --- |
| `--tool` | `ping` only | Repeat to replace the default with distinct choices from `ping`, `schemas`, `tables`, `describe`, `context`, `join`, `query` |
| `--timeout` | 5s | Positive whole milliseconds per call, bounded by expiry |
| `--limit` | 20 | 1–200 rows or paged catalog items per call |
| `--max-bytes` | 65536 | 1–1048576 structured result bytes per call |
| `--total-calls` | 10 | Admitted calls, including failures |
| `--total-rows` | 100 | Rows or paged catalog items delivered |
| `--total-bytes` | 262144 | Structured result bytes delivered |

All totals must be positive. Processes sharing an ID spend the same
[budget](mcp-grant-budgets.md), including after restart. A smaller remaining
allowance can further restrict a call. Row limits apply to paged tools.
`ping`, `describe` and `join` still spend calls and bytes.

Grant `query` only when the agent may read everything available to the
database role. Use a restricted role or an isolated dataset. For object
allowlists use a [catalog policy](mcp-policy.md). For exports use
`grants create` with [one masked report](mcp-report-grants.md) or
[reviewed SQL](mcp-sql-export.md). Session setup rejects export tools and
flags.

## Apply and launch

Repeat the reviewed command with `--apply`. Each apply creates a new grant.
The clock starts at creation, including idle time. Neither preview nor
apply opens a database, resolves credentials, writes client settings or
starts the server. Preview writes nothing, including audit records. Apply
uses the regular private grant store and the optional
[`grants create` audit event](audit.md).

```sh
lazydb agent session --conn reader --task review-42 --ttl 10m \
  --tool tables --tool describe --timeout 3s --limit 10 --max-bytes 32768 \
  --total-calls 6 --total-rows 30 --total-bytes 98304 --apply --json
```

Use `lazydb help agent session --json` for both result schemas. Piped output
defaults to JSON. Inspect `applied`, `ttl`, `grant` and `next`. Only apply
returns `grant.id`, UTC creation and expiry, status, remaining totals and
three argument arrays including the executable.

- Run `launch` under the same trusted account, config directory and profile
  environment. In a stdio client use the first element as `command` and
  the rest as `args`. Verify the tool list before sharing the connection.
- Run `check` (`lazydb grants list --json`) and match the exact ID. Check
  `remaining` even when `status` is `active`.
- Run `revoke` (`lazydb grants revoke ID --json`) when the task ends. Revoke
  the example grant now if you are continuing with the demo below.

If delivery of a receipt fails, check the local listing before retrying.
Revoke before changing a profile, its environment or credentials. A grant
follows the saved name. Keep the agent away from shell access, the store,
credentials and the database network. Revocation blocks subsequent calls
and interrupts work in progress. It cannot recall data already delivered.

## Try two live agents

This Python 3 example uses the demo profile above. It runs two local MCP
clients, revokes the first while connected and lets the second expire.
It needs no model or installed agent.

```sh
python3 - <<'PY'
import json, subprocess, time

def issue(task, tool, ttl):
    args = ["lazydb", "agent", "session", "--conn", "reader", "--task", task,
            "--ttl", ttl, "--tool", tool, "--total-calls", "2", "--json"]
    plan = json.loads(subprocess.check_output(args))
    assert not plan["applied"] and plan["grant"]["tools"] == [tool]
    return json.loads(subprocess.check_output(args + ["--apply"]))

def start(receipt):
    return subprocess.Popen(receipt["launch"], text=True, stdin=subprocess.PIPE,
                            stdout=subprocess.PIPE)

def send(server, method, params, seq=None):
    msg = dict(jsonrpc="2.0", method=method, params=params)
    if seq is not None:
        msg["id"] = seq
    print(json.dumps(msg), file=server.stdin, flush=True)
    if seq is not None:
        return json.loads(server.stdout.readline())["result"]

def connect(server, tool):
    send(server, "initialize", dict(protocolVersion="2025-06-18", capabilities={},
         clientInfo=dict(name="demo", version="1")), 1)
    send(server, "notifications/initialized", {})
    assert [t["name"] for t in send(server, "tools/list", {}, 2)["tools"]] == [tool]
    return dict(name=tool, arguments={})

a = issue("catalog", "tables", "1m")
b = issue("probe", "ping", "5s")
assert a["grant"]["id"] != b["grant"]["id"]
with start(a) as catalog, start(b) as probe:
    tables, ping = connect(catalog, "tables"), connect(probe, "ping")
    assert "structuredContent" in send(catalog, "tools/call", tables, 3)
    subprocess.check_output(a["revoke"])
    assert send(catalog, "tools/call", tables, 4)["isError"]
    assert "structuredContent" in send(probe, "tools/call", ping, 3)
    time.sleep(5)
    assert send(probe, "tools/call", ping, 4)["isError"]
grants = json.loads(subprocess.check_output(b["check"]))["grants"]
for receipt in (a, b):
    g = next(g for g in grants if g["id"] == receipt["grant"]["id"])
    print(g["task"], g["status"], g["remaining"]["calls"])
PY
```

Expect `catalog revoked 1` and `probe expired 1`. Each agent spent one
call. The denied requests spent none.

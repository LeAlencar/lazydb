# Monitor local MCP activity

Open `lazydb activity` in an operator terminal. It works without a database
target. It reads local [task grants](mcp-grants.md) even when no MCP servers
are connected. To see requests, opt in each server separately and restart it.
Use the same OS account and configuration directory for the panel and the
servers. By default the panel shows review status only. It never listens for
private requests unless you start it with `--approvals DIR`.

For example, add the environment setting to the launcher for the
[in-memory demo](mcp.md#try-the-demo).

```json
{
  "mcpServers": {
    "demo": {
      "command": "lazydb",
      "args": ["mcp", "--demo"],
      "env": {"LAZYDB_ACTIVITY": "1"}
    }
  }
}
```

Ask the client to list tables and inspect `main.orders`. Quick calls may
appear directly in **Recent**. For an existing grant, use the same environment
setting with `["mcp", "--grant", "GRANT_ID"]`. Replace `GRANT_ID` with the
ID from the operator receipt. This also works with a fixed target, policy or
discovery file. Remove the setting and restart a server to stop publishing.

## Use the panel

| Key | Effect |
| --- | --- |
| `1` Running | Inspect live tool calls, including cancellation requests |
| `2` Grants | See task grants with active ones first, then expired or revoked receipts |
| `3` Recent | Check completed calls, newest first |
| `4` Review | See requests explicitly waiting on an optional local review gate |
| Tab, Shift+Tab, left/right or h/l | Switch sections |
| Up/down or k/j, PgUp/PgDn, Home/End | Move the selection |
| Enter | Follow the selected task across sections |
| Esc in a task | Return to the original section |
| `v` on **review here** | Open that request privately in the integrated inbox |
| `c` | Request cancellation of the selected live call |
| `r` | Revoke the selected active grant in Grants or the task view |
| `y` | Confirm the displayed action |
| Esc, Enter or `n` at a prompt | Dismiss without acting |
| `q` or Ctrl+C | Close the panel and leave servers running |

Check the task, target, tool and short ID before confirming. Times of day
use your local clock. Running shows elapsed time, Grants shows age and
Recent shows duration. Without a task grant, the task label identifies the
session. Direct connections show `direct`, demo connections show `demo`
and saved profiles use a short fingerprint matching the start of the
[audit profile hash](audit.md). The panel can show the saved name when
it matches the corresponding local grant receipt.

**Cancel requested** means the operator sent a request. The server checks
for cancellation about every 250 ms while busy. A driver may take time to
stop, and a racing call may still succeed. Check Recent for the actual
outcome (`ok`, `cancelled`, `denied`, `timeout` or `error`). Cancellation
affects one call. **Revoke** invalidates the grant
for every session using it, including servers without activity enabled.
It cannot recall data already delivered. Use `lazydb grants revoke ID`
as an alternative. Neither action is an MCP tool.

The panel refreshes about once a second without animation. It honours
`NO_COLOR` and requires at least 28 columns and 8 rows for actions. Widen
the terminal for more columns.

## Follow one task

Press Enter on a grant or published call. The task view lists the local
grant, pending requests, running calls and retained outcomes. The selection
follows the same call as it changes state. A grant groups calls across
sessions by its full ID. Calls without a grant share a task only within the
same session. Reusing a label does not combine tasks.

Select a successful `run_report` or [`propose_export`](mcp-sql-export.md)
here or in Recent to see the file count,
rows per file, number of masked columns and whether the query result was
complete or truncated. This [receipt](receipts.md) summary is available
after the server accepts the export, even if the client disconnects before
receiving its response. A missing summary says nothing about files on disk.
Check the original MCP response before using an export.

## Review in the panel

On Linux or macOS, choose **one** listener for each existing, private,
operator-owned absolute directory. Keep using `lazydb approvals DIR` for the
[standalone inbox](mcp-approvals.md) or start `lazydb activity --approvals DIR`
to host it here. Launch the server with `mcp --require-approval DIR`.
Publishing activity and requiring approval are independent settings.
Run the same lazydb version on the server and in the review terminal.
Only requests sent directly to this inbox show **review here**. A local
request without a matching published call appears as **Inbox** with no
task history or cancellation control.

Press **4**, select a request and press **v**. Use at least 32 columns and
8 rows. Inspect the escaped SQL, target, limits and any parameters, masks
and destination. Use j/k or Page Down/Up to scroll. At the end, press
**a** then **Enter** to approve once, or **r** to reject. Esc cancels a
confirmation, then returns without deciding. A decision or withdrawal
returns you to the list. Check the actual outcome there or in Recent.
Quitting withdraws all pending requests in this inbox. The server still
enforces all permissions, masks, deadlines and grant checks.

## Synthetic export demo

Use two fresh Linux terminals, `jq` and the in-memory demo. In the first,
create an isolated config and a short path for the review socket. Copy the
printed directory for the second terminal.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
mkdir -m 700 "$XDG_CONFIG_HOME/reviews"
printf '%s\n' "$XDG_CONFIG_HOME"
lazydb activity --approvals "$XDG_CONFIG_HOME/reviews"
```

In the second terminal, substitute the printed directory. This creates a
[report grant](mcp-report-grants.md) for one masked CSV format.

```sh
export XDG_CONFIG_HOME=/tmp/REPLACE_ME
export ACTIVITY_DEMO=demo:
lazydb connections add reader --env ACTIVITY_DEMO
mkdir -m 700 "$XDG_CONFIG_HOME/lazydb/reports" "$XDG_CONFIG_HOME/out"
echo 'SELECT id, customer_id FROM orders ORDER BY id' > "$XDG_CONFIG_HOME/lazydb/reports/orders.sql"
grant="$(lazydb grants create --conn reader --task review-42 --ttl 10m \
  --report orders --output-dir "$XDG_CONFIG_HOME/out" --output-format csv \
  --mask customer_id --limit 2 --timeout 60s --json | jq -er .grant.id)"
LAZYDB_ACTIVITY=1 lazydb mcp --grant "$grant" --timeout 60s \
  --require-approval "$XDG_CONFIG_HOME/reviews"
```

Paste the first line into the waiting server. After the initialization
reply, paste the remaining two lines and leave stdin open.

```jsonl
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"demo","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"run_report","arguments":{"name":"orders"}}}
```

In the panel, press **4**, wait for **review-42**, then press **Enter**
and **v**. Read to the end, approve once and watch for **ok**, one file,
two rows, one masked column and **truncated**. Repeat the last JSON line
with a new ID and reject it to see **denied**. Select the grant and use
**r** then **y** to revoke it. Close the server with Ctrl+D and quit the
panel with **q**. Remove the temporary directory after inspecting the demo.

## Privacy and troubleshooting

- Use a trusted local filesystem. The SQLite store is in `activity/` beside
  the path printed by `lazydb config path`. The directory and database use
  owner-only permissions on Unix (0700 and 0600). On Windows, restrict the
  inherited directory ACL. Keep agents away from the operator's shell and
  files. The panel opens no network listener and installs no service.
- Stored metadata consists of generated identifiers, public task and grant
  IDs, a target label or fingerprint, a known tool name, timestamps,
  state and the counts and truncation flag above. Keep private details out
  of task labels and profile names. SQL, argument values, paths, filenames,
  client request IDs, error text, credentials and result rows stay out of
  the activity store. Protect the review terminal from observers, recording
  and scrollback capture.
- The panel and publishers prune completed calls and summaries after
  30 minutes and keep at most 50 across all sessions. Grant receipts have
  their own [lifecycle](mcp-grants.md#revocation-and-local-access). Each
  publisher tracks up to 512 live or unpublished calls. Excess calls can
  go unobserved. Use the separate audit log for longer-term records.
- Disconnected means no opted-in server has checked in recently. Verify the
  launcher setting and config directory. A normal exit removes live entries.
  After a crash, a missing heartbeat for 10 seconds removes them without
  claiming success or cancellation. A missing outcome is inconclusive.
- If the store or grants are unavailable, check ownership and permissions.
  The panel retries automatically. A server that cannot open its store at
  startup warns on stderr and continues without publishing. Restart that
  server after fixing access. A storage failure never grants access.

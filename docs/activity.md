# Monitor local MCP activity

Open `lazydb activity` in an operator terminal. It works without a database
target. It reads local [task grants](mcp-grants.md) even when no MCP servers
are connected. To see requests, opt in each server separately and restart it.
Use the same OS account and configuration directory for the panel and the
servers.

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
| `c` | Request cancellation of the selected live call |
| `r` | Revoke the selected active grant in Grants |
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
the terminal for more columns. Review lists calls waiting for a decision when the
server uses `mcp --require-approval DIR`. Use `lazydb approvals DIR` in a separate
terminal to read the SQL and approve or deny a request. The activity monitor
only tracks the status and leaves the server policy unchanged.

## Privacy and troubleshooting

- Use a trusted local filesystem. The SQLite store is in `activity/` beside
  the path printed by `lazydb config path`. The directory and database use
  owner-only permissions on Unix (0700 and 0600). On Windows, restrict the
  inherited directory ACL. Keep agents away from the operator's shell and
  files. The panel opens no network listener and installs no service.
- Stored metadata consists of generated identifiers, public task and grant
  IDs, a target label or fingerprint, a known tool name, timestamps and
  state. Keep private details out of task labels and profile names. SQL,
  argument values, client request IDs, error text, credentials and result
  rows stay out of the activity store.
- The panel and publishers prune completed calls at the next refresh after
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

# Review MCP calls in a separate terminal

An operator can require a decision for each `query` and `run_report` on a
[stdio server](mcp.md). This is off by default. Only the operator controls
the server arguments. Approval adds no tools, credentials, database
privileges or report destinations.

The [`propose_export` task grant](mcp-sql-export.md) always requires this
inbox. Review the exact SQL, output labels, required masks and file
destination for every proposal.

## Try the demo

On Linux or macOS, start the inbox as the user who will run the MCP server.
Use a short, private local path. The directory must already exist, belong
to that user and have no group or other permissions.

```sh
reviews="$(mktemp -d)"
printf '%s\n' "$reviews"
lazydb approvals "$reviews"
```

To review while editing SQL, open the [Agent Inbox](agent-inbox.md)
from the browser's **Ctrl+K** palette and start its listener explicitly.
To follow reviews and export outcomes in one terminal, use
[`lazydb activity --approvals "$reviews"`](activity.md#review-in-the-panel)
as the listener. Only one inbox can own a directory at a time. The keys
below describe the standalone inbox.

Use the printed absolute directory in the **operator-controlled** launch
configuration. For example, replace `/private/reviews` in this argument
array with the directory you created.

```json
["mcp", "--demo", "--require-approval", "/private/reviews", "--timeout", "60s"]
```

Have the client call `query` with `{"sql":"SELECT id FROM orders","limit":2}`.
The request waits on its original stdio connection. Keep both terminals open.

| Key | Action |
| --- | --- |
| Tab | Cycle through pending requests |
| j / k or arrows | Scroll through the selected request |
| Page Down / Page Up | Read a screen at a time |
| a then Enter | Approve once after reaching the end |
| Esc | Cancel confirmation |
| r | Reject |
| q or Ctrl+C | Exit and withdraw all pending reviews |

Use at least 32 columns and 6 rows. Resizing or changing requests clears a
pending confirmation. SQL and parameter values are untrusted data. The
display escapes controls, backslashes and non-ASCII characters, numbers SQL
lines and keeps parameters separate. Highlighting is a reading aid. The
server uses the original SQL and typed binds. The inbox has no editor.
Reject a request that needs changes, then have the client resubmit it.
Even an identical retry or another page needs its own decision.

## Scope and time limits

Use one of `--demo`, `--conn NAME`, [`--grant ID`](mcp-grants.md),
[`--policy FILE`](mcp-policy.md) or [`--discovery FILE`](mcp-discovery.md).
Save direct database targets as named profiles first. A profile's production
marker is a local setting. An unmarked profile can still reach production.
Verify what each profile and its provider reference resolve to. Provider
values, host credentials and DSNs stay outside the inbox.

- Only granted calls that pass input checks reach the inbox. Metadata tools
  keep their existing scope and run without review. On first use an admitted
  call can resolve credentials and open a connection. Discovery still lists
  public names offline.
- Check the exact session, target, scope, row and byte budgets and deadline.
  A query returns **unmasked** rows within the database role's read access.
  For a [report](mcp-reports.md), review the typed template, inputs, combined
  policy and profile masks, formats and pinned output directory. File names
  remain server-generated. All existing driver restrictions, limits, mask
  checks and report cleanup still apply after approval.
- The server checks the live grant, selected policy, profile, masks, report
  definition and directory again before execution. Restart the server after
  changing these settings and request a new review. Revoke temporary grants
  before changing a profile or its underlying data source.
- Waiting shares the call deadline (default 15 seconds) with connection
  setup and execution. The review lasts at most two minutes. Shorter policy,
  grant and client deadlines still apply. Cancellation, expiry, revocation,
  missing or disconnected reviewers, and invalid or stale replies deny the
  operation. The inbox accepts up to 32 simultaneous connections and a
  64 KiB encoded request per connection. Larger requests fail closed.

## Trust boundary

Each call uses a fresh Unix socket connection. Both endpoints verify the
peer's user ID. A decision covers one session, nonce and exact review,
including its deadline. Review data lives in memory. The inbox removes
`review.sock` on normal exit and leaves the directory to its owner. After a
crash, use a new private directory. Protect the terminal from observers,
recording and scrollback capture. Review text, bound inputs and decisions
are never written to application history or [audit records](audit.md).
The ordinary tool outcome can still be audited. SQL and inputs may of
course be visible to the agent that submitted them and to the database.

**Give the agent only the stdio connection.** An agent with shell access as
the operator could impersonate the reviewer, change the launch arguments,
read files, access credentials or start another database client. Isolate
untrusted code from that account and use a least-privileged database role.
There is no approval tool, reply token or override flag in the MCP schema.

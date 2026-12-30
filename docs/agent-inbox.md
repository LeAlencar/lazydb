# Review MCP requests in the browser

In a database tab, press **Ctrl+K**, type **Agent Inbox** and press
**Enter**. The inbox covers the operator's local MCP servers across tabs.
Check the target in each request, even if your current tab is the demo.
**Esc** from the list returns to the same tab, panel and SQL draft.
Incoming requests never open the review or move focus.

## Choose where to review

- **Status only** is the default. While open, the list reads existing
  [activity](activity.md) about once a second. Set `LAZYDB_ACTIVITY=1`
  on the MCP server to publish status. Up to 50 pending calls are shown,
  oldest first. A **+** means there may be more. A **Status** row can
  only be reviewed in the inbox already receiving it.
- **Listening** means this browser owns one [private review
  socket](mcp-approvals.md). On Linux or macOS, press **l**, type or
  paste an existing private absolute directory and press **Enter**.
  Check the escaped path first. Use **Ctrl+U** to clear or **Esc** to
  cancel. Start the MCP server with `--require-approval` and the same
  directory. Only calls sent to this socket appear as **Local**.
  These work with or without activity publishing.
- **Esc** from the list leaves the listener running. The workspace key
  hints show **Inbox** and the number of local requests, including zero.
  Reopen the palette entry from any tab. Press **s** then **y** in the
  list to stop listening and withdraw all local requests. Quitting the
  browser also withdraws them. A new browser starts in status-only mode.

Use one listener per directory. The directory must belong to your OS
account with no group or other access. If it is already in use by
`lazydb approvals` or `lazydb activity --approvals`, keep reviewing there
or stop that listener first. Use a new directory after a crash.
Treat the review terminal as private. Keep agents away from the operator's
account and do not record the screen.

## Review one call

Use at least 32 columns and 12 rows. Select a **Local** row with **j/k**
or the arrow keys. Press **v** to see its target, environment, scope,
operation, identifiers, expiry, limits and escaped SQL. For exports,
check the inputs, masks, formats, file budget and output directory.
A query returns unmasked rows. The MCP server enforces its own guardrails
and deadline independently of the active database tab.

| Keys | Action |
| --- | --- |
| j/k, arrows or Page Down/Up | Read through the request. |
| a then Enter | Approve this request once, after reaching the end. |
| r | Reject this request. |
| Esc | Disarm a confirmation, then back out without deciding. |
| c then y in the list | Request cancellation of the selected published call by its full activity ID. |

A resize disarms approval. Other arrivals cannot replace the request
under review. Closing the client, expiry or withdrawal invalidates it.
A retry always requires a new review. A decision or a cancellation request
does not prove the outcome. Check the client or **Recent** in
`lazydb activity`. Only the private review shows request contents.
The browser keeps them out of SQL history, saved sessions and Home.

## Try two synthetic requests

Use two Linux terminals. In the first, start an isolated in-memory demo.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
mkdir -m 700 "$XDG_CONFIG_HOME/reviews"
printf '%s\n' "$XDG_CONFIG_HOME"
lazydb --demo
```

Press **:** and edit the demo SQL without running it. Open **Agent Inbox**,
press **l**, enter the printed path followed by `/reviews` and press
**Enter**. Check for **Listening**, then press **Esc**.

In the second terminal substitute the printed directory.

```sh
export XDG_CONFIG_HOME=/tmp/REPLACE_ME
LAZYDB_ACTIVITY=1 lazydb mcp --demo --timeout 60s \
  --require-approval "$XDG_CONFIG_HOME/reviews"
```

Paste the first line below, wait for the initialization reply, then paste
the other lines. Keep stdin open.

```jsonl
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"demo","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"query","arguments":{"sql":"SELECT id FROM orders","limit":2}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"query","arguments":{"sql":"SELECT 42","limit":1}}}
```

Look for **Inbox 2**, then reopen **Agent Inbox**. Inspect each request
with **v**. Approve one and reject the other. Check the replies by ID
and press **Esc** to see your unchanged draft. Repeat with fresh IDs to
try cancellation or let a call time out. Stop the listener with **s**
then **y** in the list. Close the server with **Ctrl+D**.

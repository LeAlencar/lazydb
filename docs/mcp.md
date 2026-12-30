# Read-only MCP server

An MCP client can start `lazydb mcp` as a subprocess. By default it opens one
connection and exchanges JSON-RPC messages over stdin and stdout. No network
listener or separate service is needed.

## Try the demo

For clients that use an `mcpServers` configuration, add this entry and restart
the client. Use the full path to the binary if the client cannot find `lazydb`.

```json
{
  "mcpServers": {
    "lazydb-demo": {
      "command": "lazydb",
      "args": ["mcp", "--demo"]
    }
  }
}
```

Ask the client to find the foreign key from `orders` to `customers`, then show
the two largest orders with their customer names. The demo lives in memory
and needs no credentials.

For a real database, replace `--demo` with `--conn` and a saved connection name
as separate arguments, for example `["mcp", "--conn", "analytics"]`. If the
profile uses an environment variable, make it available to the child process.
Keep credentials out of command arguments and client configuration. These
single-target sessions cannot switch connections or list saved profiles.

For a short task, [create a local grant](mcp-grants.md) and start
`mcp --grant ID`. An operator can revoke it while the agent is connected.

To offer a limited set of connections, start [`mcp --discovery FILE`](mcp-discovery.md).
Call `list_connections` offline, then include the chosen public `connection`
name on every other call.

To grant a subset of tools on a fixed saved profile, use
[`mcp --policy FILE`](mcp-policy.md). The policy can restrict catalog discovery
to specific tables and views, disable arbitrary SQL and
[set an expiry and per-call limits](mcp-policy.md#set-an-expiry-and-execution-limits)
on time, rows and output bytes.

For a [reports-only session](mcp-reports.md), grant `list_reports`,
`describe_report` and `run_report` individually. The last tool creates
private masked files and returns a receipt.

For a new statement, a dedicated [SQL export grant](mcp-sql-export.md)
offers only `propose_export`. Each export needs a fresh operator decision
and returns only a receipt.

To review individual queries and report runs, open [the operator
inbox](mcp-approvals.md) with `lazydb approvals DIR` and add
`--require-approval DIR` to the server arguments.

## Default tools

| Name | Example arguments | Result |
| --- | --- | --- |
| `ping` | `{}` | Driver and default schema of the open connection |
| `schemas` | `{"limit":20}` | Visible user schemas |
| `tables` | `{"schema":"main","offset":0}` | Tables and views, across visible schemas if omitted |
| `describe` | `{"schema":"main","table":"orders"}` | Columns, indexes and foreign keys. Omitting the schema uses the default |
| `context` | `{"table":"customers","depth":1,"limit":20}` | Columns and foreign keys for a schema or the tables around one root |
| `join` | `{"from":"orders","to":"customers"}` | Shortest foreign key paths and quoted SQL templates |
| `query` | `{"sql":"SELECT id, total FROM orders ORDER BY total DESC","limit":2}` | Ordered columns, rows, `row_count` and `truncated` |

Successful calls return structured JSON and the same JSON as text. Preserve
identifier case. For composite foreign keys, pair each entry in `columns` with
the entry at the same position in `target_columns`. Map query rows to column
names by position, even when labels repeat. SQL NULL becomes JSON `null`.
Other values are strings, including numbers, empty strings and literal `"NULL"`.

## Discover relationships

`context` and `join` use the same [catalog discovery and JSON formats](catalog.md)
as the CLI. They read metadata only. They never sample rows or execute suggested SQL.

- `context` uses the default schema unless you set `schema`. Omit `table` for
  the whole schema. With an exact `table` name, `depth` defaults to 1 and
  accepts 0 through 3. Each hop follows both incoming and outgoing keys
  inside the visible schema. Use 0 to inspect only the root. Check
  `truncated` and `partial` before assuming a relationship is absent.
  For [compact context](context-budget.md), pass a positive `budget` with
  `table`. For example, `{"table":"orders","budget":1200}` prioritizes keys
  within an estimate of one token per UTF-8 byte. Use
  `{"glossary":"GMV","budget":1200}` to [search approved business terms](glossary.md)
  across the visible schema or include `table` to narrow the search.
  For [incremental context](context-incremental.md), set `"snapshot":true`
  and pass the returned `snapshot_id` as `since` on the next call.
  Handles expire on disconnect unless an operator enables
  [cross-session snapshots](context-incremental.md#reuse-a-baseline-after-an-mcp-restart).
- `join` accepts `from` and `to` as table names or `schema.table`. Provide
  `schema` separately to treat both names literally, including dots.
  Inspect `ambiguous` before choosing a path. Each step pairs `columns` with
  `target_columns` by position, even when traversing a key in reverse.
  At most eight shortest paths are returned. `truncated` indicates others exist.

## Limits and permissions

- `schemas`, `tables`, `context` and `query` return up to 20 items by default.
  Set `limit` from 1 to 200. When `truncated` is true, increase `offset` by the
  number of returned items for `schemas` and `tables`. For `context`, increase
  `limit` or choose a new root. For a single-table `query`, [start paging](query-paging.md)
  with `"page":true` and end `ORDER BY` with the full primary key. Continue
  with the same SQL and the returned `next_page_token` as `page_token`.
- Start a single statement with `SELECT`, `WITH` or `VALUES`. The driver's
  [read-only restrictions](../README.md#read-only-query-limits) also apply.
- The server limits incoming messages and individual structured results to
  1 MiB each. Request fewer rows or smaller columns if a result is too large.
  These limits bound returned data. The database may still scan a large table.
- For a [budgeted query preview](query-budget.md), send a positive `budget`
  without paging. The server fits whole rows within the requested estimate
  and all byte caps. Check `limited_by`. Zero rows with `truncated=true`
  means the first row did not fit.
- `--timeout` defaults to 15 seconds for connection setup and separately for
  each tool call. Clients can cancel a request or close stdin to end the
  session. Tool errors omit raw database messages and SQL. When `isError` is
  true, read the [error code and recovery hint](errors.md#recovery-hints)
  in `_meta.error`. Never replay an export to recover a receipt.
- Use a restricted database account with access only to data the client may
  see. Database permissions govern access across schemas and the effects of
  functions. Treat returned values, names and defaults as untrusted data.

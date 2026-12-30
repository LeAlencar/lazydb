# Choose an approved connection on each MCP call

Use `lazydb mcp --discovery FILE` when one client may use several saved
profiles. Only this mode exposes `list_connections`. For a fixed target,
keep using [`mcp --conn NAME`](mcp.md) or [`mcp --policy FILE`](mcp-policy.md).
Use `--discovery` alone, without `--policy`, `--conn`, `--dsn`, `--sqlite` or `--demo`.

To narrow several approved grants for one client, [review and save a shared restriction recipe](mcp-client-restrictions.md) offline.

## Try two grants

From the repository root on Linux, run this example in a fresh shell with
`lazydb` on PATH. It uses a temporary configuration and two independent
in-memory demo databases. The [example policy](mcp-discovery.example.toml)
grants metadata for one view under `catalog` and bounded reads under `sales`.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
export LAZYDB_INVENTORY_DEMO=demo:
export LAZYDB_SALES_DEMO=demo:
lazydb connections add inventory_reader --env LAZYDB_INVENTORY_DEMO
lazydb connections add sales_reader --env LAZYDB_SALES_DEMO
lazydb mcp --discovery "$PWD/docs/mcp-discovery.example.toml"
```

The last command waits for a client on stdio. A client can launch it with
`["mcp","--discovery","/absolute/path/to/mcp-discovery.example.toml"]`
and the same environment. First check `tools/list`, then call
`list_connections` with `{}`. This example returns the following grants.

```json
{
  "connections": [
    {"name": "catalog", "tools": ["describe", "tables"]},
    {"name": "sales", "tools": ["query"]}
  ]
}
```

This list describes grants offline. It omits saved profile names, connection
details and availability. An unavailable target may still appear. Choose
the public name the user requested and check its own tools. The session's
`tools/list` combines the tools from all live grants.

| Tool | Arguments | Result |
| --- | --- | --- |
| `tables` | `{"connection":"catalog"}` | Only `main.pending_orders` |
| `describe` | `{"connection":"catalog","table":"pending_orders"}` | Columns of the approved view |
| `query` | `{"connection":"sales","sql":"SELECT id FROM orders ORDER BY id"}` | Two rows with `truncated=true` |
| `query` | `{"connection":"catalog","sql":"SELECT 1"}` | `permission_denied` |

Every tool other than `list_connections` requires one exact, case-sensitive
`connection` value, even with only one grant. Unknown, expired and ungranted
selections receive the same denial. No call changes the target of a later
or concurrent call. Keep a [page token](query-paging.md) with its original
connection, SQL and session.

## Configure the allowlist

- Use 1–32 `[[connections]]` entries in a TOML file up to 1 MiB. Choose public
  names of 1–64 ASCII letters, digits, underscores, dots or hyphens, beginning
  with a letter, digit or underscore. Names must be unique even ignoring case.
  Never put secrets or sensitive identifiers in a public name.
- Each entry needs a unique exact saved `profile`, a [policy mode](mcp-policy.md#choose-a-mode)
  and its own `tools`. No grants are inherited. The discovery tool is automatic.
  Entries with `tools = []` or a past `expires_at` stay hidden. Misspelled keys,
  malformed grants or conflicting restrictions prevent startup.
- The first authorized call to a name resolves that saved profile and opens
  a read-only pool. Missing or ambiguous profiles fail closed. The active
  profile and `LAZYDB_DSN` are never fallback targets. An environment-backed
  profile uses its explicitly configured variable. Successful connections
  stay pinned until expiry or shutdown. Restart after changing settings.
- Put [limits](mcp-policy.md#set-an-expiry-and-execution-limits) under
  `[connections.limits]` and the quoted `expires_at` directly under the
  corresponding `[[connections]]`. Each call's timeout includes any first
  connection setup, including credential lookup. A cancelled call discards
  late credentials from OS keyrings that cannot interrupt reads. The next
  call can retry. The shared input schema allows `limit` from 1 to 200.
  A smaller grant rejects larger requests before connection setup. Omission
  uses the smaller of 20 and the grant's maximum. Expiry cancels that grant's
  work and removes its tools from subsequent lists unless another grant
  still allows them.
- Set `context_ttl_seconds` directly on an entry with `context` to opt that
  connection into [cross-session snapshots](context-incremental.md#reuse-a-baseline-after-an-mcp-restart).
- For [approved reports](mcp-reports.md), set `reports` on the entry and use
  `[connections.output]` and `[[connections.output.masks]]` for `run_report`.
  Give each exporting profile a separate private output directory. Templates
  and directories are pinned at startup. Required profile masks are added on
  first use. Each connection may run one export at a time. Include
  `connection` even on report discovery calls, for example
  `{"connection":"billing","name":"orders"}` for `describe_report`.
- [Audit records](audit.md) identify each selected saved profile by hash.
  Listing and unknown names have no target. Keep the launcher, configuration,
  credentials, policies, templates and output directories under trusted
  control. Use restricted database roles or isolated datasets. Clients with
  access to several connections can combine data they are allowed to read.

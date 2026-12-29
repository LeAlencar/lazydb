# Inspect CLI and MCP capabilities offline

`lazydb capabilities --json` describes this build and the default MCP tool
set without reading saved profiles. Use `lazydb help capabilities --json` for
the flags and JSON schemas. Follow `scoped_help` with a command name, for
example `lazydb help query --json` or `lazydb help report run --json`.
The [command index](command-help.md) adds descriptions.

## Try a synthetic policy

Run this example on Linux with `lazydb` and `jq` on PATH. The profile stores
the name of an unset environment variable. No database is needed.

```sh
(
  set -eu
  XDG_CONFIG_HOME="$(mktemp -d)"
  export XDG_CONFIG_HOME
  trap 'rm -rf "$XDG_CONFIG_HOME"' EXIT
  unset LAZYDB_CAPABILITIES_DEMO
  lazydb connections add reader --env LAZYDB_CAPABILITIES_DEMO
  cat > "$XDG_CONFIG_HOME/catalog.toml" <<'TOML'
profile = "reader"
mode = "catalog"
tools = ["tables", "describe"]
catalog = [{schema = "main", table = "orders"}]
limits.max_rows = 3
TOML
  lazydb capabilities --conn reader --json | jq .target
  lazydb capabilities --policy "$XDG_CONFIG_HOME/catalog.toml" --json |
    jq '{cli_query: (.cli.commands | index("query") != null), mcp}'
)
```

The driver is `unknown` because the URL is external. The second result has
`cli_query: true`. The MCP policy exposes only `describe` and `tables`, with
at most three tables per call. An MCP launcher cannot restrict a separate
CLI invocation. Use database permissions to control actual access.

## Read schema version 1

- `version` identifies the build. `cli` lists installed command paths,
  available drivers, drivers supporting query plans or token paging,
  read-only query limits and report formats. Check `lazydb drivers --json`
  for SQL restrictions per driver.
- `target` appears only with `--demo` or `--conn NAME`. A saved name or
  client alias must resolve unambiguously. A known driver includes
  `explain` and `query_paging` booleans. Environment, keyring and provider
  URLs leave these fields absent. An explicit field mapping can identify
  the driver without contacting the provider.
- `mcp.source` is `default`, `policy`, `grant` or `discovery`. Match the
  launch flags, choosing at most one target or scope. A [fixed policy](mcp-policy.md)
  and a [task grant](mcp-grants.md) require an exact saved profile. Check
  `mode` and the sorted `tools` list. An empty list grants nothing.
- With [`--discovery FILE`](mcp-discovery.md), `mcp.tools` is the union
  including `list_connections`. Look up the exact public name in
  `mcp.connections` and use that entry's tools and limits. Expired and
  empty entries are hidden. Database profiles are checked only on use.
- Match [`--require-approval DIR`](mcp-approvals.md) to see which tools need
  a fresh operator decision in `mcp.requires_approval`. Inspection checks
  the private directory without contacting the inbox. A SQL export grant
  requires this flag even during inspection.
- `limits.timeout_ms` reflects the shorter of `--timeout` (default 15s) and
  the policy timeout. `expires_at` can cut a call short. `default_limit`
  and `max_limit` describe tools that accept `limit`. Discovery applies
  the default on the selected connection. `max_result_bytes` bounds the
  structured JSON. For masked exports, `output` describes formats, the row
  cap and the total file byte cap. When present, `max_combined_bytes` covers
  all files plus the receipt.

Inspection ignores the active profile and `LAZYDB_DSN`, never resolves
credentials and never opens a database. It validates required local templates
and output directories without writing files. Private names, paths, SQL and
mask labels stay out of the result. Invalid configuration and expired or
revoked fixed grants fail with JSON on stderr and empty stdout.

`database_privileges` is always `unknown`. Treat the result as a snapshot.
Check the live server's `tools/list` and, in discovery mode, `list_connections`
again before use.

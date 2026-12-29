# Restrict an MCP client

Start one process per client with `lazydb mcp --policy FILE`. The operator
controls the command, environment and TOML file. A client that can change
these, run shell commands or read the same keyring can bypass this boundary.
Keep profiles, policies and database access under a separate trusted account.
The [usual MCP tools](mcp.md) remain the default. To choose a connection per
call, use a separate [discovery policy](mcp-discovery.md) with explicit grants
for each profile.

## Try a catalog grant

This Linux example uses a fresh config directory and the in-memory demo.
Run it in a subshell or a new terminal.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
export LAZYDB_POLICY_DEMO=demo:
lazydb connections add assistant --env LAZYDB_POLICY_DEMO
cat > "$XDG_CONFIG_HOME/assistant.toml" <<'TOML'
profile = "assistant"
mode = "catalog"
tools = ["schemas", "tables", "describe", "context"]
catalog = [{schema = "main", table = "pending_orders"}]
reports = []
TOML
lazydb mcp --policy "$XDG_CONFIG_HOME/assistant.toml"
```

The process waits on stdio. For an MCP client, pass
`["mcp", "--policy", "/absolute/path/to/assistant.toml"]` and the same
environment. Ask it to list tables and describe the view. Only
`main.pending_orders` is visible. Calling `query` directly also fails.

## Choose a mode

`profile`, `mode` and `tools` are required. The profile must match exactly
one saved name. Policies never expand [client aliases](clients.md).
For example, `profile = "acme/prod"` requires a saved connection literally
named `acme/prod`. If that spelling is only an alias for `acme-warehouse`,
use `profile = "acme-warehouse"`. Changing an alias cannot redirect a grant.
Other target flags are rejected and there is no fallback
to `LAZYDB_DSN`. An environment-backed profile still uses its configured
variable. Restart after changing a policy or profile. Invalid files, unknown
tools or keys, duplicate grants and conflicting restrictions prevent startup.
Files are limited to 1 MiB. Names are case-sensitive. Empty lists grant nothing.

For grants that include `context`, the optional `context_ttl_seconds`
setting enables [cross-session snapshots](context-incremental.md#reuse-a-baseline-after-an-mcp-restart).
Omit it to discard handles at disconnect.

- `catalog` permits any named subset of `ping`, `schemas`, `tables`, `describe`,
  `context` and `join`. Each call intersects the exact schema/table pairs
  in `catalog` with the current database table list. An omitted list hides
  everything. Only schemas with visible objects qualify. A hidden default
  schema is blank in `ping`. Filtering precedes paging, counts, foreign key
  traversal and join planning. References with different spelling are dropped.
  Review all metadata of approved objects, including defaults and index expressions.
- `database-role` also permits `query` when explicitly listed. It rejects
  `catalog`, even an empty list. Arbitrary read-only SQL can access metadata,
  functions and objects across schemas. This mode exposes whatever the
  database role and the selected tools can read.
- `reports-only` rejects every general database tool and the `catalog` field.
  Set `tools = []` to deny all calls. The optional `reports` list holds
  exact saved report names without extensions. Naming a report never enables
  a tool. Grant [approved report tools](mcp-reports.md) individually in any
  mode. Only `reports-only` forbids every general tool by construction.

## Set an expiry and execution limits

These settings are optional in every mode. Set `expires_at` at the top level,
before any TOML table headers. Choose a future instant for your own session.

```toml
profile = "analytics"
mode = "database-role"
tools = ["query"]
expires_at = "2030-04-30T18:00:00-03:00"

[limits]
timeout_ms = 4000
max_rows = 10
max_bytes = 65536
```

The quoted RFC 3339 timestamp needs seconds and a zone (`Z` or a numeric
offset). At or after that instant, startup fails before profile lookup.
An open server cancels in-flight calls, advertises an empty tool list on
subsequent discovery and denies further calls, including cached tools and
page tokens. The stdio session can stay open to return errors. Restart with
a new grant to extend access.

Each limit is a positive integer. Omit a key to keep the existing behavior.
Limits can only reduce what the operator, tool and database already allow.

| Key | Scope |
| --- | --- |
| `timeout_ms` | Milliseconds for database connection setup and separately for each tool call, up to 9,223,372,036,854. The shorter of this limit and `--timeout` (default 15 seconds) applies. Cancellation or expiry can stop the operation sooner. |
| `max_rows` | Set from 1 to 1,000,000. Count rows for `query` and `run_report`, schema names for `schemas`, and tables or views for `tables` and `context`. Catalog filtering happens first. Other metadata, including individual descriptions and join paths, is subject to the time and byte limits. |
| `max_bytes` | Up to 268,435,456 bytes per successful tool call. Count the UTF-8 JSON of `structuredContent` once, including escaping and any page token. Exclude the duplicate text, protocol envelope, discovery and errors. Structured JSON still has a 1 MiB ceiling. For `run_report`, add the encoded bytes of all files to the receipt size. |

The four tools with a `limit` argument advertise the smaller of 200 and
`max_rows` as their maximum. The default is the smaller of 20 and that maximum.
Larger requests fail before database work. Check `truncated` and follow
the [paging rules](mcp.md#limits-and-permissions). Each page or concurrent
call gets a fresh budget. Paging never extends the grant or a token's
15-minute lifetime. These limits do not cap total calls, database scan
cost or memory used to decode a single row.

For [approved reports](mcp-reports.md), `[output]` still requires its own
row and combined file byte limits. Both sets apply. The smaller row limit
can produce a successful truncated report. Exceeding either byte limit
rejects the whole operation, including files that have finished writing.

On failure, check [`_meta.error.code`](errors.md#mcp-clients). Expiry
returns `permission_denied`, elapsed time returns `timeout`, and an excessive
`limit` or oversized result returns `invalid_input`. A denied call returns
no structured data or receipt. Startup errors go to stderr.

## Enforce data access in the database

Use a dedicated role for each access level. Grant schema usage and SELECT on
reviewed views that expose only approved columns and rows. Remove access to
base tables, unrelated schemas, role switching and unsafe functions, including
inherited grants. Test with that role. Engines differ in how much metadata a
role can see. Reconnect after changing grants if the engine requires it.
For SQLite, give the process a separate file containing only approved data.
A catalog filter controls discovery. Only database permissions or an isolated
dataset can constrain the data a SQL statement reads.

# Restrict an MCP client

Start one process per client with `lazydb mcp --policy FILE`. The operator
controls the command, environment and TOML file. A client that can change
these, run shell commands or read the same keyring can bypass this boundary.
Keep profiles, policies and database access under a separate trusted account.
Without the flag, the [usual MCP tools](mcp.md) are unchanged.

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
one saved name. Other target flags are rejected and there is no fallback
to `LAZYDB_DSN`. An environment-backed profile still uses its configured
variable. Restart after changing a policy or profile. Invalid files, unknown
tools or keys, duplicate grants and conflicting restrictions prevent startup.
Files are limited to 1 MiB. Names are case-sensitive. Empty lists grant nothing.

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

## Enforce data access in the database

Use a dedicated role for each access level. Grant schema usage and SELECT on
reviewed views that expose only approved columns and rows. Remove access to
base tables, unrelated schemas, role switching and unsafe functions, including
inherited grants. Test with that role. Engines differ in how much metadata a
role can see. Reconnect after changing grants if the engine requires it.
For SQLite, give the process a separate file containing only approved data.
A catalog filter controls discovery. Only database permissions or an isolated
dataset can constrain the data a SQL statement reads.

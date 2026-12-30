# Narrow approved MCP access for a client

Use `lazydb mcp restrict CLIENT` to apply one TOML recipe to several
[discovery grants](mcp-discovery.md). You need an approved discovery file
for the client. Client membership alone grants no access. The command
builds a new discovery file with one policy per approved profile. It
doesn't edit the input files, change saved profiles or start a server.

## Try two synthetic profiles offline

In a fresh Linux shell with `lazydb` on PATH, create a temporary config
and two profiles. Leave both environment variables unset. Review and save
need no credentials or network access.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
cd "$XDG_CONFIG_HOME"
mkdir -m 700 reviewed
lazydb connections add test-reader --env NORTH_TEST_URL
lazydb connections add warehouse --env NORTH_WAREHOUSE_URL
lazydb clients add North --profile test-reader --profile warehouse

cat > approved.toml <<'TOML'
[[connections]]
name = "test"
profile = "test-reader"
mode = "catalog"
tools = ["tables", "describe", "context"]
catalog = [{schema = "main", table = "orders"}]

[[connections]]
name = "sales"
profile = "warehouse"
mode = "database-role"
tools = ["tables", "query"]
[connections.limits]
max_rows = 5
TOML

cat > recipe.toml <<'TOML'
version = 1
mode = "catalog"
tools = ["tables", "describe"]
catalog = [{schema = "main", table = "orders"}, {schema = "main", table = "items"}]
TOML

lazydb mcp restrict North --discovery approved.toml -f recipe.toml \
  --output-dir reviewed --dry-run --json
```

Check the effective entries before copying `review_id`. The preview lists
the allowed scope. It cannot tell whether a database object exists or
whether the role can see it.

| Connection | Profile | Tools | Catalog scope |
| --- | --- | --- | --- |
| test | test-reader | describe, tables | main.orders |
| sales | warehouse | tables | main.items and main.orders, at most five results per call |

The server also exposes `list_connections`. The recipe cannot add
`describe` to sales. Both grants have `raw_query: false`. To save, replace
`REVIEW_ID` with the reviewed ID.

```sh
lazydb mcp restrict North --discovery approved.toml -f recipe.toml \
  --output-dir reviewed --apply --review-id REVIEW_ID --json
lazydb capabilities --discovery reviewed/discovery.toml --json
```

Only after reviewing the result, point the trusted launcher at the new file
with `mcp --discovery /absolute/path/to/reviewed/discovery.toml`. Preserve
any `--require-approval` inbox and shorter `--timeout` in the launcher.
The preview assumes the default 15-second MCP timeout. A running process
keeps its original grants until restart. Retire access to older, broader
files. Changing a source policy later does not revoke a generated copy.

## Write a recipe

- Set `version = 1`, a [mode](mcp-policy.md#choose-a-mode) and a nonempty
  `tools` array. Tool names must be supported by the ordinary policy format.
  Each profile keeps only the tools common to its grant and the recipe.
  Expiry, limits and approved report output settings remain in force.
  Compiled grants omit annotations and cross-session context caching.
- In `catalog` mode, include at least one exact `schema` and `table` pair.
  Two catalog lists intersect by case-sensitive pair. A list on either
  side also narrows a `database-role` grant. The discovery filter covers
  metadata, including all visible columns of approved objects.
- `reports-only` permits only named report tools. In any mode, include
  `reports` when requesting `list_reports`, `describe_report` or
  `run_report`. Only exact report names approved on both sides remain.
  A client bookmark for a report doesn't authorize it.
- For `run_report`, give every requested report one nonempty mask list.
  For example, use the following recipe with an approved
  [report export grant](mcp-discovery.md#configure-the-allowlist) for
  `orders`. That grant must already specify its own masks, private output
  directory, formats and limits.

```toml
version = 1
mode = "reports-only"
tools = ["list_reports", "run_report"]
reports = ["orders"]
masks = [{report = "orders", columns = ["phone"]}]
```

If the grant masks `email` and the profile requires `customer_id`, the saved
policy requires all three labels. Check `mask_counts` against the private
inputs. Exact repeats count once. The preview omits labels, SQL, paths
and credentials. The compiler checks the original grants' installed
templates and output directories offline. Actual output labels can only
be checked at execution, when missing labels fail the export. Later
profile rules can add masks.

**Raw SQL follows database permissions.** Only two explicit `database-role`
grants with `query` in both tool lists can keep it. That mode rejects the
`catalog` field. Column allowlists are unsupported. A report mask hides
output cells in that report only. It cannot constrain a separate query or
the SQL in a template. Use restricted roles and reviewed views to limit
readable rows and columns, access to base tables and execution of functions.

## Review and save safely

- Use regular local TOML files up to 1 MiB each and an existing private
  output directory. Keep these files and the launcher under trusted
  operator control. Each discovery entry needs an exact, public saved
  profile name owned by the selected client. Aliases are never expanded.
  Omitted profiles get no grant. Use a separate approved file and output
  directory for each client.
- Include `--allow-production` at **both** steps for any production
  profile. Check the production flags in the plan. This acknowledgment
  applies to compiling the policy. It does not prompt on later MCP calls.
- A missing target, invalid or expired grant, unknown key, unsupported
  combination, empty tool intersection or missing common scope for a
  retained tool blocks the entire file. Correct the inputs and review again.
- Apply recomputes the review from the client, aliases, approved profiles,
  production acknowledgment, recipe, effective grants, selected templates
  and destination. A change can invalidate the ID. It grants no authority.
  Avoid concurrent edits and repeat the review after changes to credentials,
  templates, profiles or permissions.
- Save publishes `discovery.toml` privately without replacing existing files.
  Repeating the same apply accepts an identical private file. Use a new
  directory for changed output. Inspect the file if receipt delivery fails.

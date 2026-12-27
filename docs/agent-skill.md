# Use the lazydb agent skill

Copy [`skills/lazydb`](../skills/lazydb/SKILL.md) from a trusted checkout
into your client's skills directory. Keep the folder name and reload the
client. For example, from the repository root in a POSIX shell with Codex,
choose a new destination to preserve any existing skill.

```sh
dest="${CODEX_HOME:-$HOME/.codex}/skills/lazydb"
mkdir -p "$(dirname "$dest")" && mkdir "$dest" && cp skills/lazydb/SKILL.md "$dest/"
```

For CLI tasks, put [lazydb](../README.md#try-it) on PATH. Give the agent
a saved profile name and a restricted database role. For reports-only access,
expose just the [approved MCP server](mcp-reports.md) and keep shell access,
credentials and policy files separate. Installing a skill grants no access.

## Reproduce the demo tasks

From a source checkout with Go and its module dependencies, run the same
tasks against the installed executable on PATH. You can also give
`-skill-binary` an absolute path.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 -v ./cmd/lazydb -run '^TestAgentSkill$' -args -skill-binary=lazydb
```

The [test client](../cmd/lazydb/skill_test.go) reads `--help --json` before
setup. It creates a temporary home, a saved `reader` profile for the in-memory
demo, two additional demo profiles and three MCP policies. It deletes the
fixtures and exports after the run.

| Demo task | What the test verifies |
| --- | --- |
| Inspect `reader` and read the first two orders by ID. Recover from a zero limit. | The client checks the catalog, reads `invalid_input` and `correct_input` from stderr, then gets two ordered rows with duplicate labels, a null and `truncated=true`. |
| Choose between two approved connections using the [discovery example](mcp-discovery.example.toml). | The client sees only two public names, lists one approved view on `catalog` and gets a capped query result on `sales`. |
| Mask both `item` columns in that result offline. | `render` redacts both positions and preserves nulls and upstream truncation. |
| Run the approved `orders` report for shipped orders. | The client discovers the name and typed parameter. The receipt identifies one CSV with one row and more available. The test checks the effective limits and masked column position. The fixture operator verifies the actual `customer_id` mask in the file. |
| Request the same export with discovery tools only. | The client checks the session's tools and stops without a receipt or file when `run_report` is absent. |

Without `-skill-binary`, the normal Go suite runs the CLI entry point in
child processes. Both modes exercise local CLI and MCP contracts over stdio
without a model or network service. They do not evaluate a live assistant's
skill selection or decisions.

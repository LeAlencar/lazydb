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

## Try a complete delivery

Start with `lazydb help --brief --json`. Choose a command by name and pass
each word separately to [scoped help](command-help.md), for example
`lazydb help report verify --json`. Check the form's flags and schemas.
If an older build lacks either help mode, use `lazydb --help --json`.
Stop if a required check is unavailable.

Run this in a fresh Unix shell with `jq`. It uses a private directory and
the in-memory demo. The two-row preview stays partial even after [offline rendering](render.md).
For all five customers, run the reviewed query again without the preview
cap. A SQL `LIMIT` would change which rows count as the complete result.

```sh
set -eu
umask 077
work=$(mktemp -d)
cd "$work"
mkdir out
sql='SELECT name FROM customers ORDER BY customer_id'
printf '%s\n' "$sql" | lazydb --demo query --limit 2 --json > preview.json
lazydb render --mask name --json < preview.json > sample.json
jq -e '.row_count == 2 and .truncated == true' sample.json

printf '%s\n' "$sql" | lazydb --demo report --mask name --require-complete \
  --csv out/data.csv --manifest out/manifest.json --json > receipt.json
jq -e '.files == ["out/data.csv"] and .manifest == "out/manifest.json" and
  .row_count == 5 and .truncated == false and .metadata.scope == "query_result" and
  .metadata.completeness == "complete" and .metadata.masked_columns == [0]' receipt.json

lazydb report verify out/manifest.json --require-mask 0 --json > check.json
jq -e '.ok == true' check.json
printf '"name"\n' > expected.csv
for i in 1 2 3 4 5; do printf '"[REDACTED]"\n' >> expected.csv; done
cmp expected.csv out/data.csv

lazydb report bundle --receipt receipt.json --include out/data.csv \
  --zip delivery.zip --json > inventory.json
jq -e --slurpfile check check.json '(.files | length) == 1 and
  .files[0].name == "report.csv" and (.files[0].sha256 | length) == 64 and
  .files[0].sha256 == $check[0].declared.files[0].sha256' inventory.json
```

Keep a trusted copy of the manifest. [Verification](report-verify.md) checks
file integrity, declared completeness and required zero-based mask positions.
The CSV comparison separately checks the header and every redaction. Keep
the receipt and ZIP outside the verified directory. [Bundling](report-bundle.md)
copies only the exact paths selected from one receipt. Both operations work
offline. A suitable reply is “One CSV, five rows, complete. Mask at position
0 checked. Verification passed and the ZIP contains the reviewed CSV.”
Keep paths, receipts, rows and secrets private unless explicitly requested
and authorized.

If a response is lost or incomplete, [reconcile the export](receipts.md#interrupted-reports)
before any retry. Check the private destination with the operator and consult
[receipt history](report-history.md) only if enabled. For instance,
`lazydb receipts list demo --json` can locate an opted-in run offline.
An `available` status checks file metadata only. Verify against a trusted
manifest and set uncertain files aside. A new run needs fresh destinations
and may see different data.

## Reproduce the demo tasks

From a source checkout with Go and its module dependencies, exercise the
current CLI and MCP entry points in child processes. To test an executable
from the same revision, append `-args -skill-binary=lazydb` for PATH lookup
or give `-skill-binary` an absolute path.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 -v ./cmd/lazydb -run '^TestAgentSkill$'
```

The [test client](../cmd/lazydb/skill_test.go) checks the compact index
and scoped help before setup. It also checks the full guide for compatibility.
Verbose output records JSON stdout bytes including the final newline for
each help call. Keep these separate from provider-reported token counts in
the [evaluation kit](agent-evaluation.md). No model runs here.

The test creates a temporary home, a saved `reader` profile for the in-memory
demo, two additional demo profiles and three MCP policies. It deletes the
fixtures and exports after the run.

| Demo task | What the test verifies |
| --- | --- |
| Inspect `reader` and read the first two orders by ID. Recover from a zero limit. | The client checks the catalog, reads `invalid_input` and `correct_input` from stderr, then gets two ordered rows with duplicate labels, a null and `truncated=true`. |
| Mask both `item` columns in that result offline. | `render` redacts both positions and preserves nulls and upstream truncation. |
| Deliver all five demo customers with names masked. | The partial preview cannot pass a strict file export. The full receipt, manifest, redactions and offline ZIP agree. |
| Lose an opted-in export's response. | The client finds one run in private history and verifies the CSV offline without replaying SQL. |
| Choose between two approved connections using the [discovery example](mcp-discovery.example.toml). | The client sees only two public names, lists one approved view on `catalog` and gets a capped query result on `sales`. |
| Run the approved `orders` report for shipped orders. | The client discovers the name and typed parameter. The receipt identifies one CSV with one row and more available. The test checks the effective limits and masked column position. The fixture operator verifies the actual `customer_id` mask in the file. |
| Request the same export with discovery tools only. | The client checks the session's tools and stops without a receipt or file when `run_report` is absent. |

Both modes exercise local CLI and MCP contracts over stdio without a model
or network service. They do not evaluate a live assistant's skill selection
or decisions.

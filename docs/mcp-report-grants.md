# Grant a temporary MCP report export

Use a [task grant](mcp-grants.md) to let an agent run one reviewed
[report template](report-templates.md) on one saved, non-production profile.
The operator sets the lifetime, directory, formats, masks and limits. The
agent gets only the stdio connection and a receipt for each successful run.

## Try it with the in-memory demo

Run this Linux example in a fresh operator shell. It uses `jq` to extract the
grant ID. Both the profile and the output directory are temporary.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
export GRANT_DEMO=demo:
lazydb connections add reader --env GRANT_DEMO
mkdir -m 700 "$XDG_CONFIG_HOME/lazydb/reports"
out="$(mktemp -d)"
cat > "$XDG_CONFIG_HOME/lazydb/reports/orders.sql" <<'SQL'
SELECT id, customer_id, total FROM orders
WHERE id >= {{minimum:int}} ORDER BY id
SQL

grant="$(lazydb grants create --conn reader --task review-42 --ttl 10m \
  --report orders --output-dir "$out" --output-format csv --output-format html \
  --mask customer_id --limit 2 --max-bytes 65536 --timeout 5s --json |
  jq -er .grant.id)"
lazydb grants list --format table
lazydb mcp --grant "$grant"
```

The last command waits on stdio. For an operator-controlled MCP launcher,
use `["mcp", "--grant", "GRANT_ID"]` with the returned ID, the same account
and environment. Give the agent the input contract separately. In this
example, `minimum` is a required integer.

The client should find only `run_report` in `tools/list`. Send this
`tools/call` request body after initialization.

```json
{
  "name": "run_report",
  "arguments": {"name": "orders", "params": ["minimum=102"]}
}
```

Expect two generated file IDs ending in `.csv` and `.html`, `row_count: 2`,
`truncated: true`, `metadata.completeness: "incomplete"` and
`metadata.masked_columns: [1]`. The operator can inspect those files in
`$out` after the [receipt](receipts.md) arrives. The second column is
redacted. There is no MCP file download tool.

Revoke the grant when the task ends. After closing the client, run these
commands in the same shell. To stop a live export, use a second operator
shell with the same config directory and ID.

```sh
lazydb grants revoke "$grant" --json
lazydb grants list --json
```

## What the operator approves

- Choose either `--report NAME` or one or more `--tool` flags. A report grant
  requires the exact template name without `.sql`. It never grants arbitrary
  SQL, catalog access, `list_reports` or `describe_report`. The agent can
  supply that name and one `NAME=VALUE` string per required typed input.
  Omit `params` when the template has no inputs. Add a unique `request_id`
  to [recover a lost receipt](mcp-export-recovery.md) during the grant.
- Use an existing, trusted directory with a clean absolute path. Use mode
  `0700` on Unix and private ACLs on Windows. The final component cannot be a
  symlink. Repeat `--output-format` for distinct choices of `csv`, `html` and
  `xlsx`. The server creates new files exclusively.
- Supply at least one `--mask` label, even when the profile has
  [required masks](masking.md#require-masks-on-a-saved-profile). Repeat the
  flag or separate labels with commas. Every selector from both sources must
  match an output column, including for an empty result. Review the SQL and
  all unmasked columns before issuing the grant.
- Set `--limit` from 1 to 1,000,000 rows per file (default 200) and
  `--max-bytes` from 1 to 268,435,456 for all files **and** the structured
  receipt together (default 1,048,576). These limits renew on each call.
  For a single successful export across all servers, add
  [`--total-exports 1`](mcp-grant-budgets.md).
  The [task lifetime and timeout](mcp-grants.md#scope-and-receipts) also
  apply. One export can run at a time per session. Use a disk quota or
  retention policy for completed exports.

Creation works offline. The private record keeps the directory and mask
selectors, plus fingerprints of the template bytes, saved target settings,
required profile masks, directory identity and grant settings. Listings and
revocation remain available if the template or directory disappears.
`active` describes the grant's lifetime and revocation status. Startup and
calls independently check the approved scope. A changed template, target
definition, required mask or replaced directory invalidates access. Review
the change and issue a new grant. Changes to external environment values
or provider secrets cannot be detected offline. Revoke before changing them.

Keep the launcher, files and grant store under operator control. Expiry,
revocation, request cancellation, byte overruns and export failures trigger
[cleanup](mcp-reports.md#cancellation-and-shutdown) of that run's files once
the driver returns. Existing files and completed exports remain in place.

# Review a one-time SQL export over MCP

Use `propose_export` when an agent needs a masked file from a new read-only
statement. The operator chooses the database role, approves the exact SQL
in a separate terminal and keeps the files. The client receives only a
[receipt](receipts.md). It cannot fetch the files or run a separate `query`.

## Try the in-memory demo

In a Linux operator terminal, start the [approval inbox](mcp-approvals.md).
Copy the printed directory into the second terminal and leave the inbox open.

```sh
reviews="$(mktemp -d)"
printf '%s\n' "$reviews"
lazydb approvals "$reviews"
```

In a fresh second terminal on the same account, replace the path below.
This example uses `jq`, an isolated configuration and synthetic orders.

```sh
reviews=/replace/with/printed/path
export XDG_CONFIG_HOME="$(mktemp -d)"
export EXPORT_DEMO=demo:
lazydb connections add reader --env EXPORT_DEMO
out="$(mktemp -d)"
grant="$(lazydb grants create --conn reader --task orders-42 --ttl 10m \
  --tool propose_export --allow-sql --output-dir "$out" \
  --output-format csv --output-format html --mask customer_id \
  --limit 2 --max-bytes 65536 --timeout 60s --json | jq -er .grant.id)"
printf 'Output directory %s\nGrant %s\n' "$out" "$grant"
lazydb mcp --grant "$grant" --require-approval "$reviews" --timeout 60s
```

The last line starts a stdio server. Use it as the operator-controlled
launch command for an MCP client with the same environment. After
initialization, `tools/list` should contain only `propose_export`. Send
these `tools/call` parameters.

```json
{
  "name": "propose_export",
  "arguments": {"sql": "SELECT id, customer_id, total FROM orders ORDER BY id"}
}
```

Check the profile, task, role scope, deadlines, SQL, masks, directory,
formats and budgets in the inbox. Scroll to the end with Page Down.
Press `r` to reject and verify that no files appear. Submit again, then
press `a` and Enter after reviewing the new request. Even identical retries
require a fresh decision.

Expect generated CSV and HTML filenames, `row_count: 2`, `truncated: true`
and `metadata.masked_columns: [1]`. Inspect both files privately in `$out`
after success. The second column contains `[REDACTED]`. After the client
exits, run `lazydb grants revoke "$grant"` in the same shell. To revoke
during a call, use another terminal with the same config directory and ID.

## Operator boundaries

- Only a dedicated [task grant](mcp-grants.md) on one exact saved
  non-production profile can enable this tool. `--allow-sql` authorizes
  arbitrary read-only SQL for the proposed export. `--tool propose_export`
  authorizes writing files after review. Both are required, along with
  `--require-approval DIR` at launch. Other tools, saved reports, policies,
  discovery, client aliases and target overrides cannot supply this authority.
  The inbox requires Linux or macOS.
- Verify the profile and its provider before issuing the grant. A production
  marker is a local setting. Use a dedicated restricted database role or
  isolated dataset. The [driver rules](../README.md#read-only-query-limits)
  apply. Restrict functions and external access in the database. Protect
  credentials, the launcher, inbox, grant store and files from the agent.
  Give it only the stdio channel.
- Supply `sql` and optionally a unique `request_id` to
  [recover a lost receipt](mcp-export-recovery.md). A `recover_only`
  lookup requires fresh approval. Review projections, aliases, expressions and
  every unmasked output. Avoid `SELECT *`. Masks match output labels, so
  another alias or derived column can reveal the same data. Even row counts
  and truncation can disclose information. Reject unsafe requests. A grant
  needs at least one `--mask` label. Every label must match, even on empty
  results, and all occurrences are masked. Profile `required_report_masks`
  are scoped to named templates. Specify all masks for ad hoc SQL explicitly.
- Choose an existing private absolute directory owned by the operator
  (mode 0700, no final symlink). Repeat `--output-format` for distinct
  `csv`, `html` or `xlsx` files. Lazydb creates new files exclusively with
  mode 0600. Import CSV as text. Set a retention policy for successful files.
- Each call shares one timeout across review, connection setup and export.
  The shorter grant or server timeout applies (each defaults to 15 seconds).
  Review lasts at most two minutes and never extends the grant. Set
  `--limit` to 1–1,000,000 rows per file (default 200) and `--max-bytes`
  to 1–268,435,456 bytes for all files plus the structured receipt
  (default 1,048,576). These limits do not bound database scan cost.
- Changes to the saved target, grant or output directory invalidate the
  reviewed scope. Revoke before changing external provider or environment
  values, which lazydb cannot verify offline. Cancellation, expiry,
  revocation, failed mask checks and byte overruns trigger
  [cleanup](receipts.md#interrupted-reports) once the driver returns.
  Reconcile any missing receipt before retrying.

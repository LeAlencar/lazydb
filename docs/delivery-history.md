# Reconcile deliveries across the CLI, terminal and MCP

History is off by default. Add `--keep-receipts N` to the **operator's**
command. The setting lasts for that invocation only. It uses the same
[private receipt store and retention limit](report-history.md) as ordinary
CLI file reports. Each opted-in writer keeps the newest N receipts across
all profiles, from 1 to 1000. Choose the same N across writers to avoid
unexpected pruning.

| Start with | What one successful export records |
| --- | --- |
| `lazydb --conn reader report deliver orders --output-format csv --zip new.zip --keep-receipts 50` | A verified ZIP and its document formats in one entry |
| `lazydb --conn reader --keep-receipts 50` | A saved report export or a confirmed table or SQL result export on the launch profile |
| `lazydb mcp --grant ID --keep-receipts 50` | A newly accepted export under the grant |
| `lazydb mcp --policy FILE --keep-receipts 50` or `lazydb mcp --discovery FILE --keep-receipts 50` | Exports under the exact saved profile of each selected policy |

Use a public saved profile name. The CLI and terminal also accept the
built-in `--demo` as a separate target. Direct URLs and SQLite paths have
no stable profile for these new summaries. A TUI tab for another profile
does not inherit the opt-in, even on the same database. Launching without
the flag leaves prior history alone. A preview, failed export or dry run
never adds a summary.

## Try it with synthetic data

In a fresh Linux terminal, start an isolated demo profile and produce
two identical ZIPs. The second ZIP uses a fresh name.

```sh
umask 077
work=$(mktemp -d)
export XDG_CONFIG_HOME="$work" HISTORY_DEMO=demo:
unset LAZYDB_DSN LAZYDB_AUDIT_DIR
lazydb connections add reader --env HISTORY_DEMO --json
mkdir -p "$work/lazydb/reports"
echo 'SELECT id, customer_id FROM orders ORDER BY id LIMIT 2' > "$work/lazydb/reports/orders.sql"
for name in first second; do
  lazydb --conn reader report deliver orders --mask customer_id \
    --output-format csv --zip "$work/$name.zip" --keep-receipts 50 --json
done
lazydb receipts list orders --conn reader --source cli \
  --output-format zip --verification verified --json
lazydb --conn reader --keep-receipts 50
```

Expect one verified CLI entry with two rows and mask index `[1]`. In the
terminal, press **Ctrl+K**, type `report center` and press **Enter**.
Choose `orders` under **Templates**. Enter `customer_id` for masks and a
new CSV path. **Ctrl+P** reviews the sample and **Ctrl+Y** approves it.
Press **e** and review the full export before confirming with **Ctrl+Y**.
Dismiss the result, reload the center with **Ctrl+R** and tab to
**Receipts**. Filter by `tui csv`. Expect a second, unchecked summary.
Enter opens details only. The summary cannot reveal a path or run SQL.

After quitting, try the same filters without a database connection.

```sh
unset HISTORY_DEMO
lazydb receipts list orders --conn reader --source tui --format table
lazydb receipts list --conn reader --output-format csv --json
```

For a synthetic MCP example follow [the recovery exercise](mcp-export-recovery.md#try-it-with-synthetic-data)
in a fresh shell. Add `"--keep-receipts", "50"` to the server's
`subprocess.Popen` arguments after `grant`. After recovery and revocation,
`lazydb receipts list orders --conn reader --source mcp --json` should
still show a single accepted delivery.

## Read the timeline

- `--conn PROFILE` resolves an exact public name or client alias from
  local settings. No database or provider lookup occurs. Without this
  filter the local operator can search across profiles. Keep profile
  names distinct across clients, including when reassigning a profile.
- `source` is `cli`, `tui` or `mcp`. `verification` is `verified` for a
  checked delivery ZIP at creation or `unchecked` for other exports,
  including older CLI receipts. Use `--source` and `--verification` for
  exact matches. Verification says nothing about subsequent file changes.
- The positional search term also matches `metadata.scope`. A saved report,
  a full SQL read and MCP exports use `query_result`. A grid can also show
  `loaded_result`, `table_page` or `table_result`. Truncated results and
  later table pages are marked incomplete. Mask indexes start at zero in
  **exported** column order. Review the count and completeness separately.
- Repeat `--output-format` to require every listed format. A ZIP matches
  `zip` and its document formats. Terminal grids also support `json` and
  `markdown`. New summaries use file status `not_recorded` because they
  retain no paths. Only ordinary CLI file receipts support `receipts paths`
  and **Ctrl+P** in Receipts.

The store holds completion time, source, public scope, counts, mask
positions, formats and verification. Summary entries omit SQL, parameters,
labels, rows, credentials, file IDs, request IDs and paths. Identical ZIP
bytes on the same profile and template count once while retained. Each
separately confirmed terminal export and each new MCP export has its own
identity. Matching counts alone never merge deliveries. A private keyed
tag prevents duplicate writes and reuses the local `receipt-trend.key`.
Clearing history keeps the key. Losing the key prevents matching old tags.

No MCP tool or input is added. Policies, budgets, masks, approvals,
expiry and revocation still apply. A recovered response never adds a
summary, even after clearing history. History writes happen after export
acceptance. A history failure warns the operator and leaves the successful
export intact. `receipts clear --yes` removes all retained history,
including these summaries. It leaves files, [audit](audit.md), MCP
recovery records and grants untouched. Only tagged CLI report runs feed
[receipt trends](receipt-trends.md).

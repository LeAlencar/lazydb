# Find a previous report

History is off by default. Add `--keep-receipts N` to each [report](reports.md)
or [saved report](report-templates.md) export you want to remember. Choose
fresh filenames and use the demo to try it.

```sh
lazydb --demo report --csv orders.csv --html orders.html \
  --mask customer_id --limit 2 --keep-receipts 100 --json <<'SQL'
SELECT id, customer_id, total FROM orders ORDER BY id
SQL
lazydb receipts list demo --output-format csv --format table
lazydb receipts list demo --limit 5 --json
```

The example records a two-row export with `metadata.completeness` set to
`incomplete` and `metadata.masked_columns` set to `[1]`. Mask indexes start
at zero and include required profile and preset masks. See
[receipt fields](receipts.md) for the exact meanings. The original export
still returns its usual receipt, including the paths you requested.

For verified ZIPs, terminal exports and MCP sessions, see
[delivery history](delivery-history.md). These opt-in summaries use the
same timeline and retention controls and keep no file locations.

## Search offline

`lazydb receipts list [TERM]` searches public saved profile names, template
names, result scopes and target kinds (`saved`, `demo`, `direct`) by case-insensitive
substring. A client alias records the resolved profile. A preset records the
underlying template. For example, use `lazydb receipts list acme --output-format html`.
Repeat `--output-format` to require all the specified formats. Search never
matches stored paths. Add `--conn PROFILE` for an exact saved name or client alias,
`--source cli|tui|mcp` for a producer and `--verification verified|unchecked`
for the verification status at completion. Only the exact profile filter
needs local settings. Browsing never needs a database connection or
credential provider.

Results are newest first. The default page holds 20 receipts and `--limit`
accepts 1–100. JSON includes a `receipts` array and a top-level `truncated`
flag for more matches. When true, repeat the search with
`--before-id` and the last returned ID. Each receipt's own `truncated` flag
describes its export. Run `lazydb help receipts list --json` for the schema.

## Check row counts over time

For a [saved report](report-templates.md), add `--delivery-id ID` alongside
`--conn PROFILE` and `--keep-receipts N` on each run. Reuse the ID on retries.
Use [`receipts trend NAME --conn PROFILE`](receipt-trends.md) to compare
the latest delivery with previous complete deliveries offline. This reads
local profile and client settings. Older receipts without delivery tags have
unknown scope and stay out of comparisons.

## Locate one export

The list shows an ID, UTC completion time, public source, row count,
completeness, mask indexes and file formats with current status. Use the ID
from your list to reveal the recorded absolute paths for one ordinary CLI
report receipt. A summary with status `not_recorded` has no paths to reveal.

```sh
lazydb receipts paths 1 --json
```

| File status | Meaning |
| --- | --- |
| `available` | A regular file still matches the saved metadata. |
| `missing` | The recorded path is gone. The file may have moved. |
| `changed` | A different file type, replacement or modification was detected. |
| `unavailable` | The operating system could not check this path. |

The commands check file metadata only. They never open a report, rerun SQL
or search for a moved file. Size and modification time are checked on all
platforms, plus device and inode on Unix. These checks cannot verify contents.
Treat paths as private and verify the file before sharing it.

## Retention and privacy

Each successful opted-in export keeps the newest N receipts **across all
profiles** (1–1000). A smaller value prunes older entries immediately.
Concurrent writers apply their limits in commit order. Omitting the flag
leaves history alone. Failed exports, previews, dry runs, terminal-only charts,
`render` and MCP recovery calls never add receipts. A history write
failure produces a fixed warning on stderr or in the terminal dialog.
The completed files, stdout receipt and successful export status are preserved.

```sh
lazydb receipts clear --yes --json
```

The result reports how many receipts were cleared. Clearing and pruning
only remove local metadata. Manage the actual report files separately.

The SQLite file is `report-history/receipts.db` beside `config.json` (see
`lazydb config path`). Keep this directory dedicated to history on trusted
local storage. Unix permissions are owner-only, with mode `0700` for the
directory and `0600` for the database. On Windows, restrict the inherited
directory ACL to trusted accounts. History is unencrypted and each record
is limited to 64 KiB. Use public names and keep secrets out of filenames.
Saved profile names outside the [import naming rules](connections-import.md)
are withheld. Direct connections record only their target kind.

History contains no SQL, parameter values, rows, titles, column names,
credentials or vault references. The separate [audit log](audit.md) records
operations and outcomes, including failures and MCP activity, with hashed
profile names and no report paths. Each feature has its own opt-in and
retention. Clearing history leaves the audit log intact.

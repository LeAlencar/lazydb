# lazydb

Explore databases in the terminal with a keyboard or mouse. Keep a table open while you write SQL, follow foreign keys in either direction, or switch databases while a query runs. The same binary gives scripts and AI agents a JSON CLI and a [read-only MCP server](docs/mcp.md).

**PostgreSQL · CockroachDB · SQLite · MySQL · MariaDB · SQL Server · Oracle · ClickHouse**

[Download](https://github.com/LeAlencar/lazydb/releases/latest) · [Try it](#try-it) · [CLI](#run-the-same-query-from-the-shell) · [MCP](#use-an-ai-assistant) · [Reference](#reference) · [Contributing](#contributing)

![lazydb showing order 102, its customer João in Belém, and a SQL query with revenue by city](docs/images/demo-workspace.png)

## Try it

Download the [latest release](https://github.com/LeAlencar/lazydb/releases/latest) for Linux, macOS or Windows on amd64 or arm64. Extract the archive and put `lazydb` (or `lazydb.exe`) on your `PATH`. The binary needs no Go installation or external database client.

```sh
lazydb --demo
```

The screenshots and walkthrough follow `main`. If you use v0.1.0, you can run the demo right away. Build from source to try the MCP server and newer shortcuts such as **o** to follow a foreign key. Check `lazydb --help --json` for installed commands and **F1** for shortcuts.

On standalone releases that include [`lazydb update`](docs/update.md), run it to check GitHub for a newer stable version. Installation requires `lazydb update --apply` and a supported user-owned copy on Linux or macOS. Other installations use the original install method.

<details>
<summary>Build from source with Go 1.26 or newer</summary>

```sh
git clone https://github.com/LeAlencar/lazydb.git
cd lazydb
go run ./cmd/lazydb --demo
```

On Linux and macOS, `make install` installs the binary in `~/.local/bin` by default. On Windows, build it with `go build -o lazydb.exe ./cmd/lazydb`.

</details>

The demo uses an in-memory, read-only SQLite database and needs no credentials. Press **↓** to select order 102. The inspector shows João in Belém, and the SQL pane shows total revenue for each city.

On order 102, press **o** or click **Related** to open João's customer record. Press **O** and choose `main.orders` to see his orders 102 and 107. **Backspace** returns one step at a time. **Ctrl+B** then **Backspace** opens the navigation history for this tab. To browse all customers, use **4** followed by **Enter**. Press **:** to focus SQL and **F5** to run a query.

Click **Belém** in the results to see both orders from that city. Click again or press **Esc** to clear the filter. With the keyboard, press **:** then **Ctrl+O**, choose a city and press **f**. This filter works only with the built-in demo query.

Press **Ctrl+K** to find tables and commands, **F1** for shortcuts or **Ctrl+C** to quit.

## Set up your first connection

Run [`lazydb setup`](docs/setup.md) in a terminal. Choose an existing SQLite file, the name of an environment variable or a public secret reference. Review the profile, press **p** for production confirmation if needed, then **Ctrl+Y** to save. **Esc** cancels. The demo and OS keyring choices show separate instructions.

For example, choose **Environment variable name**, name the profile `analytics` and enter `DATABASE_URL`. Set that variable privately before testing and opening the profile.

```sh
lazydb --conn analytics ping --json
lazydb --conn analytics
```

Use `lazydb setup --json` to discover sources and provider executables without prompts, saved profiles or network access.

## Run the same query from the shell

Save the demo query as `sales.sql`.

```sql
SELECT city, COUNT(*) AS orders, SUM(total) AS revenue
FROM orders JOIN customers USING (customer_id)
GROUP BY city ORDER BY revenue DESC;
```

```sh
lazydb --demo query --file sales.sql
```

<img src="docs/images/cli-query.png" width="640" alt="CLI output for sales.sql with highlighted SQL and five cities ranked by revenue. São Paulo leads with two orders totaling 211.25.">

<details>
<summary>View the results as text</summary>

```text
city      │ orders │ revenue
──────────┼────────┼────────
São Paulo │      2 │  211.25
Belém     │      2 │  172.75
Recife    │      1 │   86.25
Tokyo     │      1 │   53.75
Porto     │      1 │   41.75
```

</details>

Use `--json` for scripts or redirect CSV to a file. Check `truncated` in JSON or watch stderr for a CSV truncation warning. The default limit is 200 rows.

```sh
lazydb --demo query --file sales.sql --json
lazydb --demo query --file sales.sql --format csv > sales.csv
```

To [watch changes by key](docs/watch.md), run `lazydb --demo watch --file sales.sql --key city --interval 5s`. Review the SQL and press **Enter** to start. Press **p** to pause or resume and **q** to quit.

## Render rows from another tool

An agent that already has data can [render JSON, JSON Lines or CSV](docs/render.md) without a profile or database connection. Explore the rows interactively, print a terminal table or save new CSV, HTML, XLSX and [Parquet](docs/parquet.md) files.

For a [paginated PDF](docs/pdf.md), add `--pdf sales.pdf --title 'Sales'` to `render` or `report`.

```sh
printf '%s\n' '[{"city":"Belém","orders":2},{"city":"Porto","orders":1}]' |
  lazydb render --format table
```

Use [line and bar charts](docs/charts.md) to plot result columns in the terminal or in a printable HTML report.

Use [`lazydb workbook`](docs/workbook.md) to combine reviewed local files in named Excel tabs. Choose number, date or boolean columns per sheet and keep other values as literal text.

Use [`lazydb stats`](docs/stats.md) to check NULLs, exact totals and distributions before opening a wide result. It accepts the same in-memory inputs as `render`. For a live report, try `lazydb --demo stats query 'SELECT total FROM orders' --metrics sum,mean --format table`.

To [keep a result for offline reuse](docs/saved-analysis.md), pipe trusted positional JSON into `lazydb analysis save --mask email --json`. Inspect the private ID with `lazydb analysis inspect ID --json` or pipe `lazydb analysis read ID --json` into `render` or `stats`. IDs expire after 15 minutes by default.

For a [terminal handoff](docs/saved-analysis.md#open-a-saved-analysis-in-a-terminal), run `lazydb open ID` on the same machine and account. Use `lazydb open ID --json` to check the capture, expiry, masks and completeness without printing any cells.

For a grid you can navigate, pipe a result into `lazydb render --interactive`. Try the demo, press **/** to find a value, **Enter** to inspect a row and **q** to quit.

```sh
lazydb --demo query 'SELECT id, status, total FROM orders ORDER BY id' --json |
  lazydb render --interactive
```

For [large local CSV, JSON Lines, JSON and Parquet files](docs/paged-render.md), browse on demand with `lazydb render --interactive --paged --input parquet -f sales.parquet`.

## Use an AI assistant

For Codex or Claude Code, [preview a project setup](docs/agent-init.md) with `lazydb agent init --client codex --output-dir . --demo` (or use `--client claude`). Check the file plan and tools, then repeat with `--apply` to create the skill and MCP files.

For clients that load skills, [install the portable lazydb skill and try the demo tasks](docs/agent-skill.md). The [skill](skills/lazydb/SKILL.md) discovers the installed CLI and checks which tools the current MCP server grants.

For clients that support `mcpServers`, add this entry and restart the client. It launches the [read-only MCP server](docs/mcp.md) over stdio with the same sample data. If the client cannot find `lazydb`, use the full path to the binary.

```json
{
  "mcpServers": {
    "lazydb-demo": {
      "command": "lazydb",
      "args": ["mcp", "--demo"]
    }
  }
}
```

> Which two orders have the highest totals? Show each customer's name and city, and explain how you joined the tables.

For a real database, use a restricted database role. Save an environment profile with `lazydb connections add analytics --env ANALYTICS_DATABASE_URL` and make that variable available to the client process. Replace the demo arguments with `["mcp", "--conn", "analytics"]`. Keep credentials out of prompts and client configuration.

Use [`mcp --policy FILE`](docs/mcp-policy.md) to fix a saved profile and grant only selected tools and catalog objects to one assistant. A [reports-only policy](docs/mcp-reports.md) can export masked files from approved templates and return just a receipt.

For a short task, [preview a temporary session](docs/agent-session.md) with `lazydb agent session --conn analytics --task review-42 --ttl 10m --tool tables`. Review the non-production profile, tools and limits. Repeat with `--apply` for the stdio launch command and instructions to check or revoke access.

[Task grants](docs/mcp-grants.md) also support [one masked report](docs/mcp-report-grants.md) for up to one hour. For [ad hoc SQL exports](docs/mcp-sql-export.md), grant only `propose_export` with `--allow-sql` and add `--require-approval DIR` at launch. The operator reviews every statement and the agent receives only a receipt.

For several approved profiles, [`mcp --discovery FILE`](docs/mcp-discovery.md) exposes public names and their granted tools through `list_connections`. Pass the exact `connection` name on every other call. Use [`mcp restrict CLIENT`](docs/mcp-client-restrictions.md) to narrow a client’s approved grants with a shared recipe and review the result offline.

Set `LAZYDB_ACTIVITY=1` on each MCP server and run [`lazydb activity`](docs/activity.md) in another terminal to follow tasks, inspect export summaries, cancel a call or revoke a grant. Use [`lazydb activity --approvals DIR`](docs/activity.md#review-in-the-panel) to host the private review inbox there.

Set `LAZYDB_AUDIT_DIR` to a private absolute directory to [log CLI and MCP operations](docs/audit.md), including counts, truncation and outcomes. Auditing is off by default and excludes SQL, connection details and rows.

## Reference

[SQL completion](docs/autocomplete.md) · [Query plans](docs/explain.md) · [Exports](docs/exports.md) · [Catalog and joins](docs/catalog.md) · [Shell completion](docs/completion.md)

<a name="connect"></a>

<details>
<summary><strong>Connect</strong> · profiles, production safeguards and database URLs</summary>

Run `lazydb` and press **a** to add a profile or **s** to try the demo. For scripts, supply a single explicit target or set `LAZYDB_DSN`. A flag overrides the environment. Only the interactive browser can reopen the last active ungrouped profile automatically.

To choose a client or task before connecting, set `"home": true` in your config. Press **H** in Connections or **Ctrl+B** then **0** in a workspace to try [Home](docs/home.md) without changing the startup setting.

Use [client workspaces](docs/clients.md) to group profiles, snippets and saved reports. Create an empty workspace with `lazydb clients add acme` or group existing profiles with `lazydb clients add north --profile staging --profile live`.

To add a profile to an existing client, run `lazydb connections add acme-prod --client acme --env ACME_PROD_URL --production`. See the [two-client example](docs/clients.md#add-profiles-to-existing-clients) for a complete walkthrough.

Use `lazydb clients --json` for offline discovery or press **Ctrl+B**, then **s** to browse clients without changing the active tab. After you [define an alias](docs/clients.md#choose-a-profile-with-a-short-alias), open it with `lazydb --conn acme/prod`.

Press **Ctrl+E** in Connections or the client browser to [manage clients and environments](docs/clients.md#manage-clients-and-environments). You can also search for `manage` in **Ctrl+K**.

Press **Ctrl+T** in Connections or choose **Connection health** in **Ctrl+K** to [check selected profiles](docs/connection-health.md) without opening tabs. Mark profiles with **Space** and press **Enter** to check them.

Run [`lazydb doctor`](docs/doctor.md) to check configuration, file permissions and saved profiles offline. To test connectivity, use `lazydb doctor --ping --conn staging --json` with your saved name. Doctor never falls back to `LAZYDB_DSN`.

```sh
lazydb drivers
lazydb connections add staging --env STAGING_DATABASE_URL
lazydb connections add live --env LIVE_DATABASE_URL --production
lazydb connections add reports --sqlite ./reports.db
lazydb connections --json
lazydb --conn staging ping --json
lazydb --sqlite ./reports.db
lazydb connections remove reports --yes
```

Mark a profile with `--production` when adding it, or add `"production": true` to its existing connection object. The browser displays **PROD** on the active connection and previews every SQL editor submission, including reads. Review the target and scroll through the statement with the arrow keys. **Ctrl+Y** executes it and **Esc** cancels. Duplicating a guarded tab keeps the confirmation. Mark each saved production profile. Client aliases inherit its guard. The database role still controls permissions.

An environment profile saves only the variable name. A file profile stores an absolute path. Removing a profile leaves the database intact. The connection form saves new server credentials in the [OS keyring](docs/keyring.md). Existing inline credentials stay in your configuration until you explicitly move them with `lazydb connections migrate NAME --keyring --yes`. Keep passwords out of command arguments. Temporary targets are never saved.

For [Bitwarden Password Manager](docs/bitwarden.md), use `--secret-ref bw://<item-uuid>/password` with the exact UUID of a Login item. The `bw` CLI reads the database URL from its password field.

Keep a complete server URL in a [1Password field](docs/1password.md) with `lazydb connections add acme-prod --secret-ref op://work/acme/database_url --production`. The profile stores the public reference. Each new connection reads the current field using the official `op` CLI. See the guide for private sign-in and unattended MCP setup.

For an existing [1Password database item with separate fields](docs/1password-fields.md), use `lazydb connections add orders --op-item op://work/orders --op-driver postgres`. Map custom field names with flags such as `--op-host-field server` and `--op-port-field port`.

To [register several 1Password items from one vault](docs/1password-import.md), use `lazydb connections op-list VAULT_ID databases` to choose items. Review the selection offline with `lazydb connections import-op -f selection.json --dry-run` before applying it with the review ID. Use [version 2](docs/1password-import.md#onboard-a-client-with-several-environments) to include a client, environment aliases and required report masks.

For [HashiCorp Vault KV](docs/vault.md), use `--secret-ref 'vault://secret/clients/acme/orders#database_url'`. The `vault` CLI reads the named field from a KV v1 or v2 secret.

To [review a failed connection or renamed reference](docs/reconnect.md#review-a-secret-connection), choose **Secret connection guide** in **Ctrl+K**. **Ctrl+R** reviews a saved reference offline. **F12** reads its current value and reconnects the tab.

### Connect by profile name

Set up the profile once in a trusted terminal. Use a dedicated read-only database role. Enter the database URL at the hidden prompt. The keyring must be available in the session running lazydb.

```sh
lazydb connections add acme --keyring --production
lazydb --conn acme ping --json
```

A profile name keeps credentials out of prompts. Access to the same unlocked OS account can still grant access to its keyring. To constrain an agent to one database, expose only the [read-only MCP tools](docs/mcp.md) for that profile and keep shell and keyring access separate.

To [import several profiles offline](docs/connections-import.md), adapt the [version 1 JSON manifest](docs/profiles.example.json). Review the plan before saving. The import can assign new profiles to existing clients and never replaces a saved name.

```sh
lazydb connections import --file profiles.json --dry-run --json
lazydb connections import --file profiles.json --apply --json
```

### Supported engines

| Engine | URL for `LAZYDB_DSN` or `--dsn` | Default schema and connection notes |
| --- | --- | --- |
| PostgreSQL | `postgres://user@host:5432/db?sslmode=verify-full` | `public`. Also accepts `postgresql://` and libpq key/value strings |
| [CockroachDB](docs/cockroachdb.md) | `cockroachdb://user@host:26257/db?sslmode=verify-full` | `public`. Read-only, including the SQL editor |
| SQLite | `sqlite:///absolute/path/data.db` | `main`. Use `--sqlite FILE` for an existing local file |
| [DuckDB](docs/duckdb.md) | `duckdb:./data.duckdb` | `main`. Optional native build, read-only. Check `available` in `lazydb drivers --json` |
| MySQL | `mysql://user:password@host:3306/db` | The named database. TLS verified by default |
| MariaDB | `mariadb://user:password@host:3306/db` | The named database. TLS verified by default |
| SQL Server | `sqlserver://user:password@host:1433/db` | Login's default schema, usually `dbo`. Encryption on by default |
| Oracle | `oracle://user:password@host:1521/service` | Current user schema. Service name required. No extra URL options or wallet support |
| [ClickHouse](docs/clickhouse.md) | `clickhouse://reader@host:8443/analytics` | The named database. HTTPS with certificate verification by default. SELECT only |

Percent-encode credentials in URLs. MySQL and MariaDB accept `tls=false` for isolated local testing. SQL Server also accepts the database in the `database` parameter. Oracle's `databases` command reports the connected service. Use `schemas` for visible owners. Preserve the exact case reported by the catalog.

</details>

<a name="workspaces-and-controls"></a>

<details>
<summary><strong>Workspaces and controls</strong> · shortcuts, filters and related rows</summary>

Each tab has its own connection and [SQL buffers](docs/sql-buffers.md). Each buffer keeps its draft, cursor and results. Tabs live for the current process. Click a tab or pane, select a cell, scroll results or drag the vertical and horizontal dividers. **Ctrl+K** opens the [command palette](docs/command-palette.md). Search tabs, tables, views and actions. In the demo, type `main.customers`, check the target and effect in **Preview**, then press **Enter**. **Esc** returns to your draft. The [tab indicators](docs/tab-activity.md) show running work (◌), unread results (◆) and failures (!).

To [restore named workspaces](docs/sessions.md) after a restart, enable session snapshots. Saving SQL drafts and typed filter values requires separate opt-ins.

Press **Ctrl+B**, release it, then press the next key. The footer shows the available actions.

| After Ctrl+B | Action |
| --- | --- |
| `c` or click `+` in the top bar | New tab for the current target |
| `a` / `o` / `e` | New SQL buffer, open a file or switch [SQL buffers](docs/sql-buffers.md) on this connection |
| `[` / `]` | Previous or next SQL buffer |
| `v` / `Tab` | [Split two SQL buffers](docs/sql-buffers.md#view-two-buffers), collapse or restore the split / switch SQL panes |
| `<` / `>` / `q` | Move the SQL divider left or right / close the active pane and keep its buffer |
| `f` / `Shift+S` / `d` | Save, save as or close the active SQL buffer |
| `s` | Browse [client workspaces](docs/clients.md), press `Ctrl+E` to manage them or choose a tab, profile, query or report |
| `w` or `g` | Jump by database, host, schema or table |
| `/` | [Global search](docs/search.md#global-search) across clients, profiles, the active catalog, saved queries, SQL buffers and reports |
| `m` | Search [query bookmarks](docs/bookmarks.md) for this profile. Use **Ctrl+K** → **Save query bookmark** to save the SQL draft |
| `n` / `p` / `1–9` | Next, previous or numbered tab |
| `h j k l` or arrows | Focus Explorer, SQL or table |
| `z` / `b` / `r` | Zoom pane, toggle Explorer or reset divider positions |
| `x` then `y` | Close the current tab and discard all its drafts |

| Focus | Keys | Action |
| --- | --- | --- |
| Browser | `?` or `F1` | Show shortcuts. F1 works while typing SQL |
| Browser | `Ctrl+K` | Search tabs, tables and commands. Prefix with `*` for [favorites](docs/favorites.md), `#` for [catalog objects](docs/search.md) or `@` for saved SQL |
| Browser | `Ctrl+K` → Saved reports | [Preview a masked sample and export all matching rows](docs/browser-reports.md) to new CSV and offline HTML files |
| Browser | `Ctrl+K` → Report Center | [Find templates, retained receipts and schedule outcomes](docs/report-center.md) for this profile |
| Browser | `Ctrl+K` → Report builder | [Build a template from table columns](docs/report-builder.md) and chart a masked sample |
| Browser | `Ctrl+K` → Report template editor | [Create a report from a SQL draft or edit a saved template](docs/report-template-editor.md) without running it |
| Explorer, table or palette | `Ctrl+S` | Star or unstar a table or view for this profile |
| Browser | `Tab` / `Shift+Tab` | Next / previous pane |
| Browser | `c` / `t` / `q` | Connect in a new tab / change theme / quit |
| Browser or SQL | `F12` | [Reconnect this tab](docs/reconnect.md) and keep the draft. Ctrl+X cancels the attempt |
| Browser | `/` then type | Find tables across schemas. Arrows select, Enter opens, Esc clears |
| Explorer | `j k` / `h l` / `r` | Move / fold or open / [reload catalog](docs/metadata-cache.md) |
| Explorer, Data or SQL results | `Space` | [Quick Look](docs/quick-look.md) at cached columns or the selected row. Use `F2` in the Explorer filter or Saved reports picker. `Esc` returns |
| Table | `1 2 3 4` | Data / columns / indexes / foreign keys |
| Links | `Enter` | Browse the full referenced table |
| Table | `o` / `O` | [Open the parent or choose a child relationship](docs/relationships.md) |
| Table | `Ctrl+K` → `Relationship map` | [Explore nearby tables and foreign keys](docs/relationship-map.md) |
| Table | `Ctrl+K` → `Relationship diagram` | [Trace keys across multiple tables](docs/relationship-map.md#read-the-diagram) |
| Table | `Backspace` / `Ctrl+B` then `Backspace` | Return to the previous cell / jump back several steps |
| Table | `n p` / `r` | Page forward or back by 200 rows / refresh |
| Table | `Ctrl+X` | [Cancel a table load](docs/table-loading.md) when no SQL query is running |
| Table | `e` | [Edit one cell](docs/edit.md), preview the row key and change, then confirm with Ctrl+Y. The [saved cell](docs/edit-highlight.md) is briefly underlined after refresh |
| Table | `P` | Pin the selected column on the left or unpin it. Also available in Ctrl+K |
| Table | `s` or click a header | Cycle through ascending, descending and default order |
| Table | `f` or Shift+click a header | [Filter a column](docs/filters.md). Tab cycles operators, Enter applies, Ctrl+N matches SQL NULL and Esc cancels |
| Table | `F` / `V` | Remove one filter / preview SQL and parameters. Press `y` to copy SQL |
| Table | `=` / `Esc` | Match the selected cell / clear filters and sorting |
| Table and results | `F7` | [Find, hide, reorder or resize columns](docs/columns.md). Use Shift+Left or Shift+Right to adjust width |
| Table and results | `Ctrl+K` → Column profile | Type `stats` to [check counts, distribution and exact numeric summaries](docs/stats.md#profile-a-grid-column) for the loaded rows |
| Table and results | `Ctrl+K` → Sample overview | Type `overview` to [compare visible columns and numeric histograms](docs/stats.md#compare-columns-in-a-grid) for the loaded rows |
| Table and results | `Ctrl+K` → Show sparkline | [Plot a numeric column](docs/sparklines.md) against a visible, ordered number or date |
| Table and results | `h j k l` or arrows | Select a cell, including columns outside the viewport |
| Table and results | `Ctrl+K` → Enable Vim navigation | [Optional Vim motions](docs/vim-navigation.md) for counts, column boundaries and text search |
| Table and results | `Enter` / `y` | Toggle [record view](docs/records.md) / copy cell |
| Open record | `← →` / `↑ ↓` / `/` | Compare rows at the same field / scroll lines / find a field |
| Table and results | `J` | [Explore JSON](docs/json.md). Customize the `json` binding. Copy a path with `p` or a value with `y` |
| Table and results | `g G` / `PgUp PgDn` | First or last row / scroll |
| Browser | `:` | Open or focus the SQL editor |
| SQL | `F2` or `Ctrl+Space` | [Complete names, aliases and JOINs](docs/autocomplete.md). Tab inserts and Esc dismisses |
| Browser | `F3` | [Search saved queries](docs/history.md). Ctrl+S stars a query and Ctrl+D deletes it |
| Browser | `F4` | [Inspect the estimated query plan](docs/explain.md) on PostgreSQL or SQLite |
| SQL | `F5` or `Ctrl+Enter` | Execute SQL against the target named above the editor |
| SQL | `F6` | [Run the selection or current statement](docs/statements.md). Shift+arrows select text |
| SQL | `Alt+Up` / `Alt+Down` | [Expand or shrink the selection](docs/statements.md#expand-and-shrink-a-selection) by SQL expression, clause or statement |
| SQL | `F10` | [Preview SQL formatting](docs/format.md). Enter applies, Esc cancels and Ctrl+Z undoes |
| SQL | `Ctrl+S` | [Save the active SQL buffer](docs/sql-buffers.md). An asterisk marks unsaved changes |
| SQL | `Ctrl+G` | [Edit the draft in `VISUAL` or `EDITOR`](docs/external-editor.md). Saving leaves execution to you |
| SQL | `Ctrl+O` / `Ctrl+F` | Browse results / expand editor |
| SQL | `Ctrl+K` → `focus` | [Focus on the editor or results](docs/sql-buffers.md#focus-on-the-editor-or-results). `Esc` restores the layout |
| SQL | `Alt+N` / `Esc` | [Edit repeated names with multiple cursors](docs/sql-cursors.md) / return to one cursor. Ctrl+Z undoes the group |
| SQL | `F8` / `F9` | [Previous or next result](docs/result-history.md) in this buffer. Press `V` while browsing to see its SQL |
| SQL | `Ctrl+K` → Compare SQL drafts | [Review SQL line changes and captured result differences](docs/compare-drafts.md) across buffers in the current tab |
| SQL | `F11` | [Compare two retained results](docs/compare-results.md) by one or more key columns. Also available in Ctrl+K |
| SQL | `Ctrl+P / Ctrl+N` / `Ctrl+R` | Previous or next query / clear input |
| SQL | `Ctrl+X` / `Esc` | Cancel running query / leave results or close editor |
| Anywhere | `Ctrl+C` | Quit all tabs |

In **Ctrl+K**, search for `export` to [save a table page, all matching table rows or completed SQL results](docs/exports.md) as CSV, HTML, JSON or Markdown. Choose visible or all fields, set masks and review the destination before saving. Search for a [snippet](docs/autocomplete.md#snippets) to insert it at the caret.

The editor allows writes with the connected role's privileges. It displays up to 1,000 rows with a two-minute deadline. A statement may affect more rows than are displayed. Each execution can use a different pooled connection. Keep transactions within one execution.

The UI adapts down to 32×12. Below 68 columns it shows one upper pane at a time. Set `LAZYDB_REDUCE_MOTION=1` for instant transitions or `LAZYDB_MOUSE=0` to leave mouse selection to your terminal. Clipboard copying may require a clipboard utility on Linux.

### Filtering and sorting tables

Large tables use [keyset pagination](docs/paging.md) on supported primary keys. Set `"skip_count": true` at the top level of the configuration to avoid a separate row count. A plus sign after the page number means more rows are available.

Configure the `filters` and `preview` bindings to customize **F** and **V**.

In **Data**, select `status` and press **f**, type `paid` and press **Enter**. Select `total` and press **s** twice to see the largest paid orders first. The demo shows four matches, with order 102 at the top. The SQL draft stays untouched.

The database applies the criteria before pagination. Filters use `AND`. Different operators on the same column combine, and repeating an operator replaces that criterion. **Ctrl+N** replaces the criteria for the selected column. Type `NULL` for the literal text or use **Ctrl+N** for a missing value. Each engine uses its own comparison rules. The footer shows the criteria, and the header shows the matching count once available. Tables use primary key order by default and to break ties when sorting. Without a primary key, tied rows can change order between pages.

### Record inspector

The sidebar follows the selected data row. Move across a wide table to bring the selected field into view. **Related** shows the foreign key under the cursor, or the first relationship when another column is selected. Click the target or press **o** to match all columns of the key. Press **Esc** to remove the filter and browse the full table. **Backspace** reloads the previous page with its filters, order and pin, then looks for the original cell. A [brief arrow in the table header](docs/record-motion.md) shows the direction of travel.

After the cursor rests for 120 ms, the visible inspector reads the target column metadata and up to two non-key fields from one matching row. It binds each value of a composite key separately. A NULL key skips the lookup. If a preview is unavailable, the inspector keeps the key mapping. Set `related_preview` to `false` to avoid these extra reads.

</details>

<a name="appearance"></a>

<details>
<summary><strong>Appearance</strong> · colors, profiles and keybindings</summary>

See [keyboard cues and measured theme contrast](docs/terminal-cues.md) for plain markers, reduced motion and a color-vision checklist.

Press **Ctrl+K** and choose **Edit theme** to [preview colors and styles](docs/theme-editor.md) on sample SQL and results. **Esc** discards the draft and **Ctrl+S** saves the active appearance across tabs without restarting.

Press **Ctrl+K** and search for **Appearance** to try [Catppuccin Mocha, Tokyo Night, Gruvbox Dark or Nord](docs/palettes.md). To start with a preset, set `appearance.theme` to `catppuccin`, `tokyo-night`, `gruvbox` or `nord`.

Run `lazydb config path` to locate your user configuration. Add the optional `appearance` object alongside any existing `connections` and `active_conn_index` fields. Run `lazydb config check` to validate the JSON and appearance settings offline, then restart lazydb. Both commands support `--json` and omit connection details. For a purple accent and plain navigation markers, use the [custom theme example](config.example.json).

```json
{
  "appearance": {
    "theme": "dark",
    "colors": {
      "accent": "#81E6C3",
      "secondary": "111",
      "selection": "#1D3937"
    },
    "bold": true,
    "italic": true,
    "icons": true,
    "sidebar_width": 0,
    "reduced_motion": false,
    "mouse": true,
    "related_preview": true
  }
}
```

- Choose `auto` (default), `dark`, `light` or `terminal`. Auto detects the terminal background when supported. Terminal uses ANSI colors and leaves the main background transparent. **t** toggles dark and light for this session and keeps your color overrides.
- Supply colors as `"#RRGGBB"` or quoted ANSI palette indexes from `"0"` to `"255"`. Available keys are `accent`, `secondary`, `background`, `foreground`, `sidebar`, `bar`, `selection`, `muted`, `border`, `error`, `warning` and `success`.
- Use `sidebar_width` from 16 to 80 terminal cells or `0` for automatic sizing. Dragging a divider changes the current tab. **Ctrl+B** then **r** restores your configured layout.
- Choose the font family, size and ligatures in your terminal emulator. The app controls bold and italic styling. Set `icons` to `false` for plain navigation markers. The environment switches for mouse and motion take precedence over the configuration.
- On Linux, set `"omarchy": true` in an appearance to [use the active Omarchy palette](docs/omarchy.md). Your explicit colors take precedence.

### Profiles and shortcuts

Use **Ctrl+K** to try a named appearance for the session. Set `appearance_profile` to choose one at startup. Each profile is a complete appearance with its own defaults. **Restore base appearance** returns to the original `appearance` object. Browser shortcuts are independent of typing in the SQL editor or input fields.

```json
{
  "appearance_profile": "day",
  "appearance_profiles": {
    "day": {"theme": "light", "sidebar_width": 26},
    "night": {"theme": "dark", "colors": {"accent": "#8CDDD6"}}
  },
  "keybindings": {"pin": "z", "edit": "E"},
  "snippets": {"Customer lookup": "SELECT name, city FROM customers"},
  "skip_count": true,
  "history": false
}
```

Browser shortcuts include `editor`, `find`, `connect`, `theme`, `explorer`, `sort`, `filter`, `match`, `parent`, `children`, `pin` and `edit`. Choose a single printable ASCII character other than space. Navigation keys, quit, help and the four table tabs are reserved. Run `lazydb config check` to catch conflicts before restarting. **F1** shows the active bindings.

Use [named query bookmarks](docs/bookmarks.md) to save individual SQL templates locally as plain text, even with history off. Each save needs confirmation. Parameter values are never stored in a bookmark.

To keep [SQL history and favorites](docs/history.md) across restarts, enable `"history": true`. It is off by default. The history file contains plain-text queries, including any sensitive literals.

Set `"remember_layouts": true` to [remember column widths, order, visibility and pins](docs/columns.md#remember-table-layouts) for tables on saved profiles. This is off by default. Use **Ctrl+K** → **Reset table column layout** to forget one table.

Use **Ctrl+K** → **Pane layouts** to [save and restore named pane arrangements](docs/pane-layouts.md) for a client or for local use. Set `"remember_pane_layouts": true` to keep them across launches.

</details>

<a name="cli-for-scripts-and-ai-agents"></a>

<details>
<summary><strong>CLI for scripts and AI agents</strong> · commands, formats, exit codes and query limits</summary>

Find [operations by task](docs/command-help.md#find-operations-by-task) with `lazydb help task --json`. For example, `lazydb help task delivery --json` lists ways to deliver a saved report and shows which operations read the database or write files. All help works offline.

Use `lazydb help --brief --json` for the [compact command index](docs/command-help.md#start-with-the-command-index). Then run `lazydb help query --json` or `lazydb help report preview --json` for that operation's flags, examples and JSON schemas. Use `lazydb --help --json` for the full guide, including engine restrictions.

Run [`lazydb capabilities --json`](docs/capabilities.md) to inspect CLI support and default MCP tools offline. Use `--conn NAME` for driver features or match the server's `--policy`, `--discovery` or `--grant` flags to see MCP permissions, approvals and limits. Database privileges remain unknown.

Inspect the target before proposing SQL. The following walkthrough runs entirely on the sample database.

```sh
lazydb --demo ping --json
lazydb --demo databases --json
lazydb --demo schemas --json
lazydb --demo search customer_id --json
lazydb --demo context main --limit 10 --json
lazydb --demo context main --table customers --depth 1 --json
lazydb --demo context --table orders --budget 1200 --format markdown
lazydb --demo join orders customers --json
lazydb --demo tables main --json
lazydb --demo describe main orders --json
printf '%s\n' 'SELECT id, total FROM orders ORDER BY id' | lazydb --demo query --limit 2 --json
```

```json
{"columns":["id","total"],"row_count":2,"rows":[["101","92.75"],["102","154.25"]],"truncated":true}
```

- In the browser, **Ctrl+K** → [Compare environments](docs/compare-environments.md) reviews two saved schemas, then optionally compares the active draft by key after confirmation.
- [`lazydb diff query --from staging --to production --key id -f items.sql`](docs/query-diff.md) compares a reviewed read-only query by key. Use `--mask` for sensitive columns and check `truncated` before interpreting missing rows.
- [`lazydb diff --from staging --to production`](docs/schema-diff.md) compares the two saved connections’ default schemas read-only. Check `partial`, both issue lists and `different_dialects` before interpreting differences. For files, use [offline diff](docs/diff.md).
- [`context` and `join`](docs/catalog.md) inspect catalog metadata. Use `context` for a schema snapshot or [budgeted context](docs/context-budget.md) and `join` for shortest paths over declared foreign keys. Inspect `ambiguous` and `truncated` before choosing a path. Generated SQL is returned for review.
- [`lazydb mcp --demo`](docs/mcp.md) starts a single-target MCP server over stdio. The default tools are `ping`, `schemas`, `tables`, `describe`, `context`, `join` and `query`.
- [`lazydb completion bash|zsh|fish`](docs/completion.md) generates a completion script offline. Choose one shell.
- `tables` lists visible tables and views. Pass schema and table as separate arguments for names containing dots. `describe` includes types, nullability, defaults, primary keys, indexes and outgoing foreign keys. Pair `columns` and `target_columns` by index within each foreign key.
- Each result row is an array in column order, preserving duplicate labels. SQL NULL becomes JSON `null`. Other values are strings. Numeric formatting depends on the driver. Oracle NUMBER can omit trailing fractional zeros.
- `row_count` counts returned rows. The default `query` limit is 200, adjustable with `--limit` from 1 to 10,000. The default `--timeout 15s` covers connection and database work.
- For a [budgeted JSON preview](docs/query-budget.md), use `query --json --budget 1200`. Lazydb estimates one token per serialized UTF-8 byte. Check `limited_by` and `truncated` before interpreting the returned rows.
- For a single table, [`query --page --limit 20`](docs/query-paging.md) returns JSON and a `next_page_token` when truncated. End `ORDER BY` with the complete primary key and repeat the SQL with `--page-token` to continue.
- Database commands default to JSON on redirected stdout and a table on a terminal. Use `--json` or `--format table` to pin the format. JSON contains no terminal styling. Use `NO_COLOR=1` for plain CLI text.
- Exit codes are **0** for success, **1** for runtime errors and **2** for invalid usage. In JSON mode stderr carries one error object with `message`, `code` and `action`. Direct query failures include a [diagnostic category and hint](docs/errors.md#query-diagnostics). PostgreSQL can also provide `sqlstate`, `position`, `line` and `column`. See [CLI and MCP error codes](docs/errors.md) for retry guidance and a Python example.

### Reports for a client

Add [`--dry-run`](docs/report-dry-run.md) to `report` or `report run` to check inputs and plan the export offline. For example, `lazydb report -f orders.sql --csv orders.csv --dry-run --json` lists the formats and deferred checks without opening a database or creating files.

Review a [daily, weekly, monthly or cron report schedule](docs/report-schedules.md) offline with `lazydb schedule plan dispatch -f daily.toml`. After explicit enablement, `lazydb schedule run dispatch` checks once and exits. Use `lazydb schedule list` for the last success and failure. No timer is installed.

For a [saved report](docs/report-templates.md), inspect parameters offline with `lazydb report describe NAME`. Then [preview a masked sample](docs/report-preview.md) with `lazydb --conn acme report preview NAME --mask email --limit 5`. Preview runs a read-only query and creates no files.

To [compare two periods](docs/report-compare.md) without printing rows, use `lazydb --conn shop report compare sales --period month --before 2026-01 --after 2026-02 --param customer=7 --key sku --value amount`. Check `truncated` before interpreting the counts and totals.

Set [required report masks](docs/masking.md#require-masks-on-a-saved-profile) on a client profile to hide selected columns in named previews, exports, dashboards and approved MCP runs even when you omit `--mask`. Direct SQL, including `report -f`, stays outside these rules.

To reuse the same masks in preview and export, [save a report preset](docs/report-presets.md). Use `report preview --preset NAME` and `report run --preset NAME --output-dir DIR` with an explicit target each time. Extra `--mask` flags add columns.

Use [`--pdf FILE`](docs/pdf.md) for a printable report with page numbers and repeated column headers.

This example uses a saved read-only profile and a reviewed SQL file to generate CSV and HTML in one query.

```sh
lazydb --conn acme report -f orders.sql --csv orders.csv --html orders.html \
  --title 'Monthly orders' --timeout 2m --json
```

Combine saved reports with shared parameters in a [printable offline dashboard](docs/dashboards.md).

For a [local executive package](docs/report-package.md), run `lazydb --conn acme report package -f package.json --zip orders.zip --dry-run`. Omit `--dry-run` to produce a branded HTML overview, complete CSV files and a SHA-256 inventory in one ZIP.

The [report](docs/reports.md) streams all rows by default. Check the [JSON receipt](docs/receipts.md) for `row_count`, `truncated`, `files` and `metadata` describing completeness, limits and masked columns. The HTML works offline and contains no automatic query or connection details. The CSV preserves raw fields. Import them as text in spreadsheets. Both files contain the data you selected. Review them before sharing.

Use [`--require-complete`](docs/receipts.md#require-a-complete-export) with `report`, `report run`, `batch report` or `render` to discard file exports when rows are missing or completeness is unknown.

Add `--keep-receipts 100` to a file export with `report` or `report run` to save a [private report history](docs/report-history.md). Search offline with `lazydb receipts list`. Reveal one receipt's paths with `lazydb receipts paths ID` or **Ctrl+P** in [Report Center](docs/report-center.md) → **Receipts**. [Delivery history](docs/delivery-history.md) uses the same opt-in flag for path-free summaries of verified ZIPs, terminal exports and MCP exports.

For saved reports, also supply `--delivery-id ID` per delivery and reuse it on retries. [Compare row counts offline](docs/receipt-trends.md) with `lazydb receipts trend sales --conn reader --warn-percent 25`.

For one [verified local delivery](docs/report-deliver.md), use `lazydb --conn acme report deliver orders --output-format csv --output-format html --zip orders.zip --json`. Add `--dry-run` to plan offline. Keep the stdout receipt private.
Add [`--review --timeout 3m`](docs/report-deliver.md#review-the-exact-csv-and-html-before-publication) to inspect the actual masked CSV and HTML in a terminal and confirm the verified ZIP without a second query.

Save the export's JSON stdout as `orders.json`. After reviewing the files, [create an offline ZIP](docs/report-bundle.md) with `lazydb report bundle --receipt orders.json --include orders.csv --include orders.html --zip delivery.zip`. It includes a readable summary and a SHA-256 inventory.

For repeated [saved reports](docs/report-templates.md), use `report run NAME --output-dir DIR --output-format csv` to [generate fresh filenames](docs/report-output-directory.md). Repeat `--output-format` for each additional file.

Use [`lazydb batch check sales --clients north,south --json`](docs/batch-check.md) to check declared schema requirements against live catalogs without running the report.

To [run one report for several clients](docs/batch-reports.md), start with `lazydb batch report sales --clients north,south --param month=2026-01 --output-dir exports --output-format csv --output-format html --dry-run --json`. Each target gets separate files and a receipt. Add `--retry-failed MANIFEST` to retry only unsuccessful targets.

For [one verified ZIP per client](docs/batch-deliver.md), use `lazydb batch deliver sales --clients north,south --param month=2026-01 --output-dir exports --output-format csv --output-format html --dry-run --json`. Remove `--dry-run` to create complete deliveries with separate private receipts.

Set [a client theme](docs/report-themes.md#set-a-client-default) once to reuse a logo, colors, language, dates and currency in HTML reports. Preview it offline with `render --client NAME --html NEW.html` or override it with `--report-theme FILE`.

For columnar analysis, use [`--parquet FILE`](docs/parquet.md) alone or alongside the other report formats. It preserves exact decimal text, binary values and NULLs.

### Read and run SQL

To [review an agent's proposal](docs/draft.md), run `lazydb draft --demo -f report.sql` or pipe SQL to `lazydb draft --conn staging`. The editor connects to the chosen target and opens an unsaved copy without running the SQL.

```sh
lazydb sql --file report.sql                         # inspect offline
lazydb --conn staging explain --file report.sql --json
lazydb --conn staging query --file report.sql
lazydb --conn staging query --format csv < report.sql > report.csv
lazydb --conn staging query --format table < report.sql
```

`sql`, [`explain`](docs/explain.md) and `query` accept a quoted argument, `--file PATH` or stdin. Use `--` before a SQL argument that begins with a dash. On SQLite and PostgreSQL, `explain` shows the estimated operator tree without running `ANALYZE`.

Wide CLI results expand into records. Tables display SQL NULL, literal text NULL and empty text as `NULL`, `'NULL'` and `''`. CSV includes a header. NULL and empty strings both export as empty fields. Truncation warnings go to stderr.

### Read-only query limits

Use a restricted database account for automation. The `query` command is intended for one read-only statement. Driver checks and transaction modes cannot replace server permissions or prevent all side effects of functions.

- PostgreSQL uses a read-only transaction and the extended protocol.
- [CockroachDB](docs/cockroachdb.md) uses the same transport and accepts one `SELECT`, `WITH` or `VALUES` in a read-only transaction.
- SQLite opens files read-only, enables `query_only` and accepts `SELECT`, `WITH`, `VALUES` or `EXPLAIN`.
- [DuckDB](docs/duckdb.md) accepts bounded `SELECT`, `WITH` or `VALUES` queries on one trusted file with external access and extension downloads disabled.
- MySQL and MariaDB use a read-only transaction, restrict statement types and reject file exports and executable comments.
- SQL Server runs a single `SELECT` as a derived table and rolls the transaction back. Paging generates a catalog-checked `SELECT` with an outermost `ORDER BY` in the same rollback mode. Leading CTEs, `INTO`, remote rowsets and sequence calls are unsupported. Use a login limited to the required reads.
- Oracle requires a `SELECT` in a read-only transaction. The CLI rejects `SYS`, leading `WITH`, locking reads, `INTO` and `NEXTVAL`. Cancelling a read or truncating a streamed export retires that Oracle session so a delayed cancellation cannot interrupt the next query.
- [ClickHouse](docs/clickhouse.md) accepts one `SELECT` with `readonly=1` across the CLI, TUI and MCP. Restrict table access, external sources and resource usage on the server. Token paging and cell editing are unavailable.

</details>

## Contributing

[Open an issue](https://github.com/LeAlencar/lazydb/issues/new) with steps to reproduce, your OS, terminal, database engine and lazydb version. Use the demo or a small synthetic dataset. Remove credentials and customer data from logs and screenshots.

For a pull request, see the [code map and testing guide](AGENTS.md). Keep the change focused, add a test for the behavior and run `make check` locally. For interface changes, include a screenshot from the demo.

The [first-use study kit](docs/first-use/README.md) covers navigation and safe exports with a fresh demo, participant tasks and a facilitator scoring guide.

Use the [offline agent evaluation kit](docs/agent-evaluation.md) to replay simulated CLI and MCP tasks for Codex and Claude without contacting a model.

Use the [performance benchmarks](docs/benchmarks.md) to compare catalog search, wide grid navigation and streaming CSV exports on synthetic data.

<a name="development-and-packaging"></a>

<details>
<summary><strong>Development and packaging</strong> · local CI, database tests and release archives</summary>

Run `make check` for formatting, vet, a build, race tests and CLI smoke tests. SQLite and demo tests run without a server. See [AGENTS.md](AGENTS.md) for opt-in database tests.

On Linux, repeat the [keyboard journeys in a pseudo-terminal](docs/pty.md) to check first-run navigation, safe exports and recovery from an interrupted editor.

Run the full CI matrix locally with Bash, Docker, Go, Make, jq, tar, zip, unzip and sha256sum or shasum. Use a local Linux Docker engine with support for the SQL Server and Oracle images. Review the [Microsoft SQL Server license terms](https://aka.ms/useterms) before accepting them for the temporary Developer instance.

```sh
ACCEPT_EULA=Y make ci
```

The local job ignores inherited targets, uses disposable loopback ports and removes its containers and volumes on exit. It runs the race tests with PostgreSQL 16, 17 and 18 alongside SQLite, MySQL 8.4, MariaDB 11.4, SQL Server 2022 and Oracle Free 23. It builds all six archives and smoke-tests the extracted native binary when the host is a release target. Cross-compilation checks the other platforms' build metadata. Use the [native validation runner](docs/native.md) for interactive checks on each platform.

For a release, run `ACCEPT_EULA=Y make ci VERSION=vX.Y.Z` from the clean release commit. To repeat packaging and validation alone, run the following command with the intended version.

```sh
make -j2 verify-dist VERSION=vX.Y.Z
```

Optionally [compare the candidate's performance](docs/release-performance.md) with saved captures from the previous release and keep the JSON report with the release checks.

The build creates archives for Linux, macOS and Windows on amd64 and arm64 in `dist/`. Hosted workflows only run on manual dispatch. To opt in to a hosted draft, dispatch the release workflow against a version tag. Review the uploaded packages before publishing. See the [release checklist](TODO.md) and [MIT license](LICENSE).

Maintainers can [prepare Homebrew, AUR, Scoop and WinGet manifests offline](docs/packages.md) from the six stable release archives and their checksums. Channel submission is manual.

</details>

## License

[MIT](LICENSE)

# lazydb

Explore databases in the terminal with a keyboard or mouse. Keep a table open while you write SQL, follow a foreign key to its parent, or switch databases while a query runs. The same binary gives scripts and AI agents a JSON interface.

## Try it

Build from this checkout with Go 1.26 or newer. The binary needs no Go installation or external database client.

```sh
make install
lazydb --demo
```

The default install directory is `~/.local/bin`. To run without installing, use `go run ./cmd/lazydb --demo`. On Windows, build with `go build -o lazydb.exe ./cmd/lazydb`.

The demo opens a read-only SQLite database in memory, selects **orders** and runs a join. Press **4** followed by **Enter** to follow the customer relationship. **Backspace** returns to orders. Press **:** to edit the query and **F5** to run it.

```sql
SELECT city, COUNT(*) AS orders, SUM(total) AS revenue
FROM orders JOIN customers USING (customer_id)
GROUP BY city ORDER BY revenue DESC;
```

```text
city      │ orders │ revenue
──────────┼────────┼────────
São Paulo │      2 │  211.25
Belém     │      2 │  172.75
Recife    │      1 │   86.25
Tokyo     │      1 │   53.75
Porto     │      1 │   41.75
```

## Connect

Run `lazydb` and press **a** to add a profile or **s** to try the demo. For scripts, supply a single explicit target or set `LAZYDB_DSN`. A flag overrides the environment. Only the interactive browser can reopen the last active profile automatically.

```sh
lazydb drivers
lazydb connections add staging --env STAGING_DATABASE_URL
lazydb connections add reports --sqlite ./reports.db
lazydb connections --json
lazydb --conn staging ping --json
lazydb --sqlite ./reports.db
lazydb connections remove reports --yes
```

An environment profile saves only the variable name. A file profile stores an absolute path. Removing a profile leaves the database intact. The interactive password field saves plain text in the OS user configuration directory, usually `~/.config/lazydb/config.json` on Linux, with mode 0600 on Unix. Prefer an environment profile and avoid passwords in command arguments. Temporary targets are never saved.

| Engine | URL for `LAZYDB_DSN` or `--dsn` | Default schema and connection notes |
| --- | --- | --- |
| PostgreSQL | `postgres://user@host:5432/db?sslmode=verify-full` | `public`. Also accepts `postgresql://` and libpq key/value strings |
| SQLite | `sqlite:///absolute/path/data.db` | `main`. Use `--sqlite FILE` for an existing local file |
| MySQL | `mysql://user:password@host:3306/db` | The named database. TLS verified by default |
| MariaDB | `mariadb://user:password@host:3306/db` | The named database. TLS verified by default |
| SQL Server | `sqlserver://user:password@host:1433/db` | Login's default schema, usually `dbo`. Encryption on by default |
| Oracle | `oracle://user:password@host:1521/service` | Current user schema. Service name required. No extra URL options or wallet support |

Percent-encode credentials in URLs. MySQL and MariaDB accept `tls=false` for isolated local testing. SQL Server also accepts the database in the `database` parameter. Oracle's `databases` command reports the connected service. Use `schemas` for visible owners. Preserve the exact case reported by the catalog.

## Workspaces and controls

Each tab has its own connection, SQL draft, results, history and pending operations. Tabs live for the current process. Click a tab or pane, select a cell, scroll results or drag the vertical and horizontal dividers. **Ctrl+K** opens a searchable workspace picker. A hollow circle marks an inactive tab, a diamond signals background activity that finished, and an exclamation mark signals a failure.

Press **Ctrl+B**, release it, then press the next key. The footer shows the available actions.

| After Ctrl+B | Action |
| --- | --- |
| `c` or click `+` in the top bar | New tab for the current target |
| `w` or `g` | Jump by database, host, schema or table |
| `n` / `p` / `1–9` | Next, previous or numbered tab |
| `h j k l` or arrows | Focus Explorer, SQL or table |
| `z` / `b` / `r` | Zoom pane, toggle Explorer or reset divider positions |
| `x` then `y` | Close the current tab and discard its draft |

| Focus | Keys | Action |
| --- | --- | --- |
| Browser | `?` or `F1` | Show shortcuts. F1 works while typing SQL |
| Browser | `Tab` / `Shift+Tab` | Next / previous pane |
| Browser | `c` / `t` / `q` | Connect in a new tab / change theme / quit |
| Browser | `/` then type | Find tables across schemas. Arrows select, Enter opens, Esc clears |
| Explorer | `j k` / `h l` / `r` | Move / fold or open / reload catalog |
| Table | `1 2 3 4` | Data / structure / indexes / foreign keys |
| Links | `Enter` / `Backspace` | Follow a foreign key / return to the previous table |
| Table | `n p` / `r` | Page forward or back by 200 rows / refresh |
| Table and results | `h j k l` or arrows | Select a cell, including columns outside the viewport |
| Table and results | `Enter` / `y` | Toggle full record / copy cell |
| Table and results | `g G` / `PgUp PgDn` | First or last row / scroll |
| Browser | `:` | Open or focus the SQL editor |
| SQL | `F5` or `Ctrl+Enter` | Execute SQL against the target named above the editor |
| SQL | `Ctrl+O` / `Ctrl+F` | Browse results / expand editor |
| SQL | `Ctrl+P / Ctrl+N` / `Ctrl+R` | Previous or next query / clear input |
| SQL | `Ctrl+X` / `Esc` | Cancel running query / leave results or close editor |
| Anywhere | `Ctrl+C` | Quit all tabs |

The editor allows writes with the connected role's privileges. It displays up to 1,000 rows with a two-minute deadline. A statement may affect more rows than are displayed. Each execution can use a different pooled connection. Keep transactions within one execution. Table pages use primary key order when available. Other tables and views have no guaranteed order.

The UI adapts down to 32×12. Below 68 columns it shows one upper pane at a time. Set `LAZYDB_REDUCE_MOTION=1` for instant transitions or `LAZYDB_MOUSE=0` to leave mouse selection to your terminal. Clipboard copying may require a clipboard utility on Linux.

## CLI for scripts and AI agents

Discover commands, flags, engine restrictions and the result contract with `lazydb --help --json`. Inspect the target before proposing SQL. The following walkthrough runs entirely on the sample database.

```sh
lazydb --demo ping --json
lazydb --demo databases --json
lazydb --demo schemas --json
lazydb --demo tables main --json
lazydb --demo describe main orders --json
printf '%s\n' 'SELECT id, total FROM orders ORDER BY id' | lazydb --demo query --limit 2 --json
```

```json
{"columns":["id","total"],"row_count":2,"rows":[["101","92.75"],["102","154.25"]],"truncated":true}
```

- `tables` lists visible tables and views. Pass schema and table as separate arguments for names containing dots. `describe` includes types, nullability, defaults, primary keys, indexes and outgoing foreign keys. Pair `columns` and `target_columns` by index within each foreign key.
- Each result row is an array in column order, preserving duplicate labels. SQL NULL becomes JSON `null`. Other values are strings. Numeric formatting depends on the driver. Oracle NUMBER can omit trailing fractional zeros.
- `row_count` counts returned rows. The default limit is 200, adjustable with `--limit` from 1 to 10,000. When `truncated` is true, narrow the query or page with deterministic ordering. The default `--timeout 15s` covers connection and database work.
- Database commands default to JSON on redirected stdout and a table on a terminal. Use `--json` or `--format table` to pin the format. JSON contains no terminal styling. Use `NO_COLOR=1` for plain CLI text.
- Exit codes are **0** for success, **1** for runtime errors and **2** for invalid usage. In JSON mode errors appear on stderr as one object, such as `{"error":{"message":"division by zero","sqlstate":"22012"}}`. PostgreSQL errors include position and hint when available.

### Read and run SQL

```sh
lazydb sql --file report.sql                         # inspect offline
lazydb --conn staging query --file report.sql
lazydb --conn staging query --format csv < report.sql > report.csv
lazydb --conn staging query --format table < report.sql
```

Both `sql` and `query` accept a quoted argument, `--file PATH` or stdin. Use `--` before a SQL argument that begins with a dash. Wide CLI results expand into records. Tables display SQL NULL, literal text NULL and empty text as `NULL`, `'NULL'` and `''`. CSV includes a header. NULL and empty strings both export as empty fields. Truncation warnings go to stderr.

### Read-only query limits

Use a restricted database account for automation. The `query` command is intended for one read-only statement. Driver checks and transaction modes cannot replace server permissions or prevent all side effects of functions.

- PostgreSQL uses a read-only transaction and the extended protocol.
- SQLite opens files read-only, enables `query_only` and accepts `SELECT`, `WITH`, `VALUES` or `EXPLAIN`.
- MySQL and MariaDB use a read-only transaction, restrict statement types and reject file exports and executable comments.
- SQL Server runs a single `SELECT` as a derived table and rolls the transaction back. Leading CTEs, `INTO`, remote rowsets and sequence calls are unsupported. Use a login limited to the required reads.
- Oracle requires a `SELECT` in a read-only transaction. The CLI rejects `SYS`, leading `WITH`, locking reads, `INTO` and `NEXTVAL`.

## Development and packaging

Run `make check` for formatting, vet, a build, race tests and CLI smoke tests. SQLite and demo tests run without a server. See [AGENTS.md](AGENTS.md) for opt-in database tests.

```sh
make -j2 dist VERSION=v0.1.0
(cd dist && sha256sum --check sha256sums.txt)
```

The build creates archives for Linux, macOS and Windows on amd64 and arm64 in `dist/`. The tag workflow runs CI before preparing a draft release for manual review. See the [release checklist](TODO.md) and [MIT license](LICENSE).

# lazydb

A keyboard-driven PostgreSQL browser and a command line for scripts and AI agents. Open the terminal UI to explore a database, print a SQL file without executing it, or inspect a schema and query it as JSON.

```text
1 │ SELECT c.name, c.city, sum(o.total) AS spent
2 │ FROM customers c
3 │ LEFT JOIN orders o ON o.customer_id = c.id
4 │ GROUP BY c.id ORDER BY spent DESC NULLS LAST;

name    │ city      │  spent
────────┼───────────┼───────
João    │ Belém     │ 350.00
Marina  │ São Paulo │  72.20
Akira   │ 東京      │   8.35
Beatriz │ NULL      │   NULL

4 rows · 2.558ms
```

## Start here

Build from a checkout with Go 1.25.8 or later. The resulting binary runs without Go installed.

```sh
go build -o bin/lazydb ./cmd/lazydb
./bin/lazydb --help
./bin/lazydb sql "SELECT 'Olá' AS greeting, 42 AS answer"
./bin/lazydb
```

On first launch press **a** to add a connection. To put the local build on your Go binary path, run `go install ./cmd/lazydb`.

## Connections

- Use `lazydb --conn local` to open a saved connection. `lazydb connections` lists names only.
- For a temporary connection, set `LAZYDB_DSN` or pass `--dsn`. An explicit `--conn` or `--dsn` takes precedence over the environment. Choose one flag.
- CLI commands require an explicit target or `LAZYDB_DSN`. The interactive browser can also reopen the active profile.
- The connection form stores passwords in plain text in the OS user config directory, usually `~/.config/lazydb/config.json` on Linux. Files are written with mode 0600 on Unix. Temporary connections are never saved. Avoid passwords in shell arguments and history.

## For scripts and AI agents

Start with `lazydb --help --json` for machine-readable command, flag and result descriptions. The following examples use an existing profile named `local`.

```sh
lazydb connections --json
lazydb --conn local databases --json
lazydb --conn local schemas --json
lazydb --conn local tables public --json
lazydb --conn local describe public orders --json
lazydb --conn local query 'SELECT id, total FROM public.orders ORDER BY id' --limit 10 --json
```

`tables` without a schema lists all visible user tables and views. `describe` includes column types, nullability, defaults, primary keys, indexes and outgoing foreign keys. The target columns of a composite foreign key are in the same order as its source columns. Pass schema and table as separate arguments for names containing dots. A single table name defaults to `public`.

### Query contract

`query` accepts **one statement** and runs it in a PostgreSQL read-only transaction. Use a restricted database role for automation. The interactive editor allows writes subject to the connected role's privileges.

```sh
printf '%s\n' "SELECT 42 AS id, NULL AS note, '9.50'::numeric AS total" | lazydb --conn local query --json
```

```json
{"columns":["id","note","total"],"row_count":1,"rows":[["42",null,"9.50"]],"truncated":false}
```

- Rows are positional arrays in column order. Duplicate labels are preserved. SQL NULL becomes JSON `null`. Every other value is PostgreSQL text, preserving decimals, large integers and timestamps.
- `row_count` counts returned rows. The default limit is 200, adjustable with `--limit 1` through `--limit 10000`. When `truncated` is true, narrow the selection or page with a deterministic `ORDER BY`. Use SQL `LIMIT` to shape the server plan. `--timeout 15s` is the default deadline for the connection and database work.
- Database commands and `connections` default to JSON on redirected stdout and a table on a terminal. Use `--json` or `--format table` to pin the format. JSON contains no terminal styling. Set `NO_COLOR=1` for plain CLI text.
- Exit codes are **0** for success, **1** for runtime errors and **2** for invalid usage. In JSON mode errors go to stderr as one object, for example `{"error":{"message":"division by zero","sqlstate":"22012"}}`. Server errors include `position` and `hint` when provided.
- `--format csv` works with `query` and writes a header. SQL NULL and empty strings both export as empty fields. Truncation warnings go to stderr.

## Read and run SQL

```sh
lazydb sql --file report.sql                        # inspect offline
lazydb --conn local query --file report.sql         # execute
lazydb --conn local query --file report.sql --format csv > report.csv
lazydb --conn local query --format table < report.sql
```

Both `sql` and `query` accept one quoted argument, `--file PATH` or stdin. Use `--` before a SQL argument that begins with a dash. In a terminal, keywords, comments, quoted text, parameters and numbers get distinct colors. Wide CLI results expand into records. The viewer marks embedded line breaks with `↵` and displays SQL NULL, literal text and empty text as `NULL`, `'NULL'` and `''`.

## Interactive controls

| Focus | Keys | Action |
| --- | --- | --- |
| Browser | `?` or `F1` | Shortcut guide. F1 works while typing SQL |
| Browser | `Tab` / `Shift+Tab` | Next / previous panel |
| Browser | `c` / `t` / `q` | Connections / theme / quit |
| Explorer | `/` then type | Find tables across schemas. Arrows select, Enter opens, Esc clears |
| Explorer | `j k` / `h l` / `r` | Move / fold or open / reload catalog |
| Table | `1 2 3` | Data / structure / indexes |
| Table | `n p` / `r` | Page forward or back by 200 rows / refresh |
| Table and results | `h j k l` or arrows | Select a cell, including columns outside the viewport |
| Table and results | `Enter` / `y` | Toggle full record / copy the selected cell |
| Table and results | `g G` / `PgUp PgDn` | First or last row / scroll |
| Browser | `:` | Open or focus SQL editor |
| SQL | `F5` or `Ctrl+Enter` | Execute one statement. F5 works on terminals that merge Enter and Ctrl+Enter |
| SQL | `Ctrl+O` / `Ctrl+F` | Browse results / expand editor |
| SQL | `Ctrl+P / Ctrl+N` / `Ctrl+R` | Previous or next query / clear input |
| SQL | `Ctrl+X` / `Esc` | Cancel running query / leave results or close editor |
| Anywhere | `Ctrl+C` | Quit |

The editor keeps history in memory, shows up to 1,000 rows and has a two-minute query deadline. A statement with `RETURNING` can affect more rows than are displayed. Each execution uses the pool independently. Do not split a transaction across executions. Table pages use primary key order when available. Tables and views without a primary key have no guaranteed order. Copying uses the OS clipboard and may require a clipboard utility on Linux.

## Development

```sh
make build
make run
make test
make lint
make check
make dist VERSION=dev
```

`make check` builds the binary, checks formatting, runs vet and the race detector, and exercises JSON help. Set `LAZYDB_TEST_DSN` to a disposable PostgreSQL database to include integration tests. The integration suite has been verified on PostgreSQL 16, 17 and 18. `make dist` cross-compiles Linux, macOS and Windows binaries for amd64 and arm64 into `bin/`.

See [AGENTS.md](AGENTS.md) for the code map and [TODO.md](TODO.md) for release work.


## License

MIT

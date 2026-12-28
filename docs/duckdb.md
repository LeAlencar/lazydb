# Read a local DuckDB database

Use an existing, trusted DuckDB file. The adapter always opens it read-only,
including in the terminal editor. Close any writer before connecting.

## Check the build

Run `lazydb drivers --json` or `lazydb --help --json`. Find the entry with
`"id":"duckdb"` and check `available`. The six portable archives and ordinary
Go builds omit the native adapter. They report `available: false`, give setup
instructions and reject DuckDB targets without opening the file.

For a native build, use a source checkout, the Go version in [go.mod](../go.mod)
and a working cgo toolchain. The [official DuckDB Go client](https://duckdb.org/docs/2.0/clients/go/overview)
uses C++ and links a prebuilt DuckDB library. No DuckDB CLI or server is
required. This build supports the driver's bundled targets on Linux and macOS
(amd64 and arm64) and Windows (amd64). Windows arm64 uses the portable build.
On Linux use compatible build and runtime system libraries. For Windows
compiler requirements see the [driver setup guide](https://github.com/duckdb/duckdb-go#installation).

```sh
CGO_ENABLED=1 go build -tags duckdb -o ./bin/lazydb-duckdb ./cmd/lazydb
./bin/lazydb-duckdb drivers --json
```

The matching adapter tests use only temporary files. Run
`CGO_ENABLED=1 go test -tags duckdb -run DuckDB ./internal/db ./internal/cli ./internal/tui ./internal/mcpserver`.

## Select one file

Use `--dsn duckdb:PATH` or set `LAZYDB_DSN`. Relative paths resolve from the
process working directory. For an absolute path, use `duckdb:///data/sales.duckdb`
or `duckdb:C:/data/sales.duckdb` on Windows. Use forward slashes and URL-escape
spaces as `%20`. Hosts, in-memory databases, SSH, options, fragments and
paths containing `?` or `#` are unsupported. A missing file is never created.

For a file with an `orders` table, try the following from the checkout.

```sh
export SALES_DB='duckdb:./sales.duckdb'
./bin/lazydb-duckdb --dsn "$SALES_DB" ping --json
./bin/lazydb-duckdb --dsn "$SALES_DB" schemas --json
./bin/lazydb-duckdb --dsn "$SALES_DB" tables main --json
./bin/lazydb-duckdb --dsn "$SALES_DB" describe main orders --json
printf '%s\n' 'SELECT id, total FROM main.orders ORDER BY id' |
  ./bin/lazydb-duckdb --dsn "$SALES_DB" query --limit 20 --json
```

To reuse an environment-backed profile, run
`./bin/lazydb-duckdb connections add sales --env SALES_DB`. Keep the variable
set when starting `./bin/lazydb-duckdb --conn sales`. Use an absolute path for
profiles that need to work across directories.

## Browse and query

With no command, `./bin/lazydb-duckdb --dsn "$SALES_DB"` opens the TUI. Choose
a table or view, filter or sort it, and page through results. The catalog
includes column types, primary keys, secondary indexes and paired foreign
keys. Preserve the spelling of identifiers. Double embedded double quotes
inside quoted names. The default schema is `main`.

The editor and CLI accept a single query beginning with `SELECT`, `WITH` or
`VALUES`. Writes, cell edits, connection settings, `ATTACH`, `COPY`, extension
commands and plan inspection are unavailable. Use **Ctrl+X** to cancel a
running editor query or `--timeout` for the CLI. The editor shows up to 1,000
rows. Check `truncated` in CLI and MCP results. For a simple ordered query
ending in the complete non-null primary key, use [query paging](query-paging.md).

The driver materializes the native result. lazydb applies the row limit and
one lookahead row inside DuckDB. Use an explicit positive `--limit` for reports
and statistics. In the terminal, export the current page or SQL result snapshot.
Full-table exports and unbounded SQL reruns are disabled.
An aggregate or sort may still process the entire table. A query that needs
to spill to disk can fail. Cast complex values to `VARCHAR` in SQL when you
need DuckDB's own textual representation.

## Agent access

Start the tagged executable with `mcp --conn sales` for one trusted file or
use an [MCP policy](mcp-policy.md) bound to that saved profile. The existing
[MCP tools and limits](mcp.md) apply. No tool selects a file, installs an
extension or grants broader access. A catalog policy can limit visible
objects and omit SQL entirely. A query grant gives access to **all data in
the file**, including views and engine metadata. DuckDB has no per-user
database role to narrow this grant. Use a separate, curated file when an
agent must see only a subset.

lazydb disables external access, automatic extension installation and loading,
community extensions and persistent secrets. It locks the settings before
exposing the connection. SQL cannot scan neighboring files, fetch remote data
or write exports. Explicit lazydb report destinations are handled separately
by lazydb, subject to the applicable report policy.

DuckDB runs inside the lazydb process. Row and response limits do not bound
computation, memory usage or the size of a single value. Follow
[DuckDB's security guidance](https://duckdb.org/docs/2.0/operations_manual/securing_duckdb/overview)
for untrusted files or SQL. Run the process in an isolated environment with
only the chosen database mounted read-only, no network and appropriate CPU
and memory limits.

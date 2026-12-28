# ClickHouse

Use the `clickhouse` driver for database discovery, table and view browsing,
and read-only analytics. It uses the [ClickHouse HTTP interface](https://clickhouse.com/docs/interfaces/http)
with the Go standard library. All six standalone builds include the driver.

## Connect

Supply a URL such as `clickhouse://reader@host:8443/analytics` through
`LAZYDB_DSN`, a saved environment or keyring profile, or a secret reference.
Specify a user, host and database. HTTP Basic authentication excludes
colons in usernames. Percent-encode credentials and database
names. Choose the HTTP service port. The default is HTTPS on 8443 with
certificate and hostname verification. The only URL option is `tls=true`
or `tls=false`. The latter sends unencrypted HTTP, including credentials,
and defaults to 8123. Reserve it for isolated local tests. Native TCP ports
9000 and 9440 are unsupported.

With a restricted URL already in `LAZYDB_DSN`, try the following commands.

```sh
lazydb ping --json
lazydb schemas --json
lazydb tables analytics --json
lazydb describe analytics events --json
printf '%s\n' 'SELECT number FROM numbers(5) ORDER BY number' |
  lazydb query --limit 2 --timeout 10s --json
```

The final command returns two rows with `truncated: true`. Open `lazydb`
to browse tables, sort and filter, or run a SELECT in the editor. For MCP,
grant only the tools the client needs. The same driver checks apply to
`query` and approved reports. Existing MCP policy, row and byte limits apply.

## Server requirements

Use a dedicated account with [read-only permissions](https://clickhouse.com/docs/operations/settings/permissions-for-queries)
and `SELECT` only on approved objects. Limit catalog visibility and access
to external sources, table functions, files, network destinations, named
collections and executable functions. A SELECT can invoke server-side code
or read other data. Client-side SQL checks cannot enforce those boundaries.
The browser reads `system.databases`, `system.tables` and `system.columns`.
Check which metadata and view results the account can see.

Every request sets `readonly=1`. Opening the connection checks
`currentDatabase()` and the effective read-only setting. Use a compatible
profile and configure `cancel_http_readonly_queries_on_client_close=1`
for server cancellation on disconnect. Apply server limits on execution
time, memory, rows and bytes read, and result size. Choose overflow modes
that throw on limit violations. Silent server-side truncation cannot be
detected by the client.

## Scope and limits

- Each request accepts a single SELECT. Leading WITH, locking reads, INTO,
  FORMAT, TOTALS, SETTINGS, heredocs and multiple statements are unsupported.
  Quote names that conflict with these keywords. Editing, transactions,
  schema comparison and estimated plans are unavailable.
- A database is a schema. Discovery omits system databases and temporary
  tables. Column types, nullability and default expressions come from
  [system.columns](https://clickhouse.com/docs/operations/system-tables/columns).
  The index and foreign key lists are empty. A [MergeTree primary key](https://clickhouse.com/docs/resources/develop-contribute/introduction/architecture)
  can contain duplicates. It cannot identify a row for editing or token
  paging. Browser pages use LIMIT and OFFSET. Sort by a unique column for
  consistent pages on unchanged data.
- Browser filters and template arguments travel separately as String
  parameters. Use explicit conversions in SQL for other types. For example,
  `SELECT toInt64({{count:int}})` converts an integer template parameter.
- The driver reads [positional JSON rows](https://clickhouse.com/docs/interfaces/formats/JSONCompactEachRowWithNamesAndTypes)
  with names and types. Integer and decimal tokens retain the server's digits.
  SQL NULL stays distinct from empty text and the string `NULL`. Arrays,
  tuples and maps retain their JSON representation. Configure
  [`output_format_json_quote_denormals=1`](https://clickhouse.com/docs/operations/settings/formats#output_format_json_quote_denormals)
  in the server profile or select `toString(column)` when NaN and infinities
  matter. Otherwise ClickHouse can serialize them as JSON null. Use
  `hex(column)` for arbitrary bytes. Each encoded row or header must fit in 16 MiB.
- The CLI and MCP query limits use one extra row to detect truncation.
  Interactive SQL stops at 1,000 rows. Streaming reports read all matches
  unless limited. Closing the HTTP response on cancellation, timeout or
  truncation stops client reads. Use SQL LIMIT to reduce server work and
  set server-side quotas independently.

## Isolated integration test

From a checkout with Go and a local Linux Docker engine, run
`GOFLAGS=-p=2 GOMAXPROCS=2 bash scripts/test-clickhouse.sh`. The script
builds a Linux test binary, creates a resource-limited ClickHouse 25.8
container with only loopback, seeds synthetic tables and a view, then runs
the test as a restricted database user. It removes the container and its
volumes on exit. The ordinary test suite uses synthetic HTTP responses and
does not require ClickHouse.

# Browse CockroachDB read-only

Choose **CockroachDB** in the connection form or use the lazydb scheme
`cockroachdb://`. For a CockroachDB connection string that starts with
`postgresql://`, change the scheme to `cockroachdb://`. The `postgres://`
and `postgresql://` schemes and libpq keyword strings still select PostgreSQL.

## Connect

Use one host, a username and a database name. The default SQL port is
26257. The default TLS mode is `verify-full`, including hostname verification.
For example, a certificate-based URL might look like this.

```text
cockroachdb://reader@db.example:26257/orders?sslmode=verify-full&sslrootcert=/certs/ca.crt&sslcert=/certs/client.reader.crt&sslkey=/certs/client.reader.key
```

Keep the full URL in your OS keyring, an environment variable or a supported
secret provider. Percent-encode reserved characters. Use pgx-compatible
[connection parameters](https://docs.cockroachlabs.com/docs/stable/connection-parameters),
including a single URL-encoded `options` value for cluster routing if needed.
The form uses the OS keyring. Use a full URL for custom certificate paths.
Use `sslmode=disable` only with an isolated insecure test node.

If `ORDERS_URL` contains the URL, save just its variable name and verify
that `ping` reports `cockroachdb` and default schema `public`.

```sh
lazydb connections add orders --env ORDERS_URL
lazydb --conn orders ping --json
lazydb --conn orders schemas --json
lazydb --conn orders tables public --json
lazydb --conn orders describe public invoices --json
printf '%s\n' 'SELECT id, total FROM public.invoices ORDER BY id' |
  lazydb --conn orders query --limit 20 --json
```

## Restrict access

Ask the database administrator for a dedicated login with access only to
the objects needed. For an existing `reader` user, an administrator connected
to `orders` could apply these [grants](https://docs.cockroachlabs.com/docs/stable/grant).

```sql
GRANT CONNECT ON DATABASE orders TO reader;
GRANT USAGE ON SCHEMA public TO reader;
GRANT SELECT ON TABLE public.invoices TO reader;
```

Review inherited roles and grants to `public` too. Server permissions remain
essential because read-only transactions cannot prevent all function side
effects. Lazydb sets the session default to read-only and runs user SQL in
a [read-only transaction](https://docs.cockroachlabs.com/docs/stable/begin-transaction).
Start each query with `SELECT`, `WITH` or `VALUES`. Send one statement at a time.

## Supported operations

- **CLI** supports database and schema discovery, tables and views, columns,
  indexes, foreign keys, `context`, `join`, bounded queries and streaming
  reports. Check `truncated` before treating a result as complete. Use
  `--limit` to cap a report.
- **TUI** supports browsing, sorting, filters, parent and child navigation,
  read-only SQL, cancellation and exports. The editor shows up to 1,000 rows.
- **[MCP](mcp.md)** supports the existing read-only tools with the same grants,
  row limits, byte limits and deadlines. Approved reports require a policy.
  Start a fixed session with `lazydb --conn orders mcp`.

[Query paging](query-paging.md) requires an explicit schema and an order
ending in the complete visible primary key. Quote mixed-case names with
double quotes. The browser can still use offsets on views and tables without
visible keys, where row order can vary. The [catalog](https://docs.cockroachlabs.com/docs/stable/information-schema)
omits hidden columns from the grid and excludes stored and implicit index
columns from the displayed index keys.

Cell editing, writes, PostgreSQL query plans and schema comparison are
unavailable. Lazydb does not automatically retry transaction conflicts.

## Disposable integration test

Use a separate, freshly started single node that you are authorized to run.
Bind its SQL and HTTP listeners to loopback and use a temporary store. The
test creates and drops a uniquely named schema, tables and a view. Use an
account allowed to create those fixtures only on that disposable node.

```sh
LAZYDB_TEST_COCKROACHDB_DSN='cockroachdb://root@127.0.0.1:26257/defaultdb?sslmode=disable' \
  GOFLAGS=-p=2 GOMAXPROCS=2 go test -tags cockroachdb -race -count=1 \
    -run Cockroach ./internal/db ./internal/cli ./internal/mcpserver
```

Stop the node and discard its store afterward. These opt-in tests run
separately from the regular local matrix.

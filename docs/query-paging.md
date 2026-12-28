# Paging read-only queries

Use `query --page` to fetch small JSON results. An ordinary `query` keeps its
existing limits and output, even when it returns `truncated: true`.

## Try it

This shell example uses the demo database and `jq`. It prints four pages of
two, two, two and one row, keeping each continuation out of the displayed data.

```sh
sql='SELECT id, status FROM orders ORDER BY status, id'
result=$(lazydb --demo query --page --limit 2 "$sql") || exit 1
while true; do
  printf '%s\n' "$result" | jq 'del(.next_page_token)'
  token=$(printf '%s\n' "$result" | jq -er '.next_page_token') || break
  result=$(lazydb --demo query --limit 2 --page-token "$token" "$sql") || exit 1
done
```

For [MCP](mcp.md), call the existing `query` tool with
`{"sql":"SELECT id, status FROM orders ORDER BY status, id","page":true,"limit":2}`.
To continue, send the same `sql` and the returned `next_page_token` as
`page_token` in the same session. Both interfaces accept page sizes from 1
through 200. The default is 200 for CLI and 20 for MCP. You can change the
size between requests. A token implies paging.

## Required order

Select `*` or a comma-separated list of column names from one base table.
Use an optional schema prefix and end with `ORDER BY` on distinct column
names, each optionally followed by `ASC` or `DESC`. A single trailing
semicolon is allowed. Omit expressions, aliases, comments, joins, filters,
grouping and SQL row limits. Use ordinary `query` for other statements.

Check `describe` for the primary key. The final sort terms must include
**every primary key column** in any order. Each must be non-nullable.
For a key on `(tenant_id, id)`, use `ORDER BY status DESC, tenant_id, id`.
Ordering by `status, id` alone could tie rows across tenants. Sort columns
can be omitted from the projection. A unique index alone does not qualify.

| Engine | Naming and supported tables |
| --- | --- |
| SQLite and demo | Default schema `main`. Use double quotes for exact names. Nullable primary keys are rejected. Binary comparisons break remaining ties if the key index and column use different collations. |
| PostgreSQL | Always specify `schema.table`. Unquoted names fold to lowercase. Use double quotes to preserve case. Ordinary tables without inheritance children and partitioned tables with non-deferrable keys qualify. |
| [CockroachDB](cockroachdb.md) | Always specify `schema.table`. Unquoted names fold to lowercase. Use double quotes to preserve case. The complete primary key must be visible. An implicit hidden `rowid` cannot be used for continuation tokens. |
| MySQL and MariaDB | Use exact names and backticks for quoting. Use permanent InnoDB tables with permission to select all columns. |
| SQL Server | Use exact names and brackets for quoting. The primary key index must be enabled. |
| Oracle | Unquoted names fold to uppercase. Use double quotes to preserve case. Use permanent tables with an enabled, validated, non-deferrable key. |

## Continuations and changes

Read `rows` by position against `columns`. SQL NULL stays JSON `null`.
`row_count` counts only this page. lazydb checks one extra row and returns
`next_page_token` only when `truncated` is true. An exact-size final page
needs no extra call. A table that shrinks can yield an empty final page.

Each call checks the key again and runs a fresh read with a bound offset
and row limit. An unchanged table produces the same ordered rows as one
unpaged read. Inserts, deletes or sort changes can shift positions, causing
skips or repeats. Reusing a token reads that position again. Large offsets
may be slow. Use a single [report](reports.md) when you need one execution.

Repeat the exact SQL and connection. All tokens in a traversal expire 15
minutes after the first request. Restart after expiry or a target change.
The encrypted token holds only the offset and deadline. The CLI binds it
to the resolved connection, profile and SSH settings using a random private
`query-page.key` beside `config.json`. Removing that file invalidates CLI
tokens. MCP uses a fresh in-memory key for each server session.

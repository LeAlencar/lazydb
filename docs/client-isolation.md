# Client isolation regression tests

Run the synthetic example from the repository root. The tests create temporary
SQLite databases and profiles and use an in-memory keyring. They need no
database server, saved credentials or running terminal.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -race -count=3 -run '^TestClientIsolation' \
  ./internal/cli ./internal/mcpserver ./internal/tui
```

## What to expect

The [CLI test](../internal/cli/client_isolation_test.go) saves one `orders`
template containing `SELECT email, tag FROM orders`. All three databases
can run that SQL, including the unrelated remembered profile used for
`LAZYDB_DSN`. Both the preview and the CSV must contain exactly one row.

| Selection | email | tag |
| --- | --- | --- |
| `--conn north/live` | `[REDACTED]` | `tag_north` |
| `--conn south/live` | `mail_south` | `[REDACTED]` |

The bare alias `live` fails. After removing North's mock keyring entry,
another export to North must fail with an empty output directory. For a
manual walkthrough, see [Try two synthetic clients](clients.md#try-two-synthetic-clients).

The [MCP tests](../internal/mcpserver/client_isolation_test.go) switch between
two grants for `main.orders`. Only one grant exposes the related `hidden`
table. Distinct column names identify the database behind each response.
Another grant names a CLI alias and appears in offline discovery, but fails
on use because no saved profile has that exact name. In the export test,
a SQLite callback pauses North while South finishes the same report.
Cancelling North must remove only its partial file. A retry checks both
directories, including the different masks in the saved CSVs.

The [terminal test](../internal/tui/client_isolation_test.go) runs identical
SQL in two tabs and controls when each batch reaches the editor. It cancels
North, delivers a late reply with South active and retries in the background.
Only the selected client's rows should appear at either terminal width.

## Access boundaries

[Client groups](clients.md) organize profiles and local aliases. They grant
no permissions. A profile's required masks apply to its named reports.
Direct SQL can still read what the database role allows. Use separate roles
or isolated datasets to restrict rows. [MCP discovery](mcp-discovery.md)
requires an explicit public connection on every call except `list_connections`.
Its [catalog policy](mcp-policy.md) controls which metadata is visible.

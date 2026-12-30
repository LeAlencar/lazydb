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

## Exercise 100 client workspaces

The [inventory test](../internal/cli/client_inventory_test.go) normally uses
six clients. Run the same checks once with 100 from the checkout root on
Unix. It needs Go and a writable temporary directory. The outer directory
also contains Go's temporary build files, so allow space for a test build.

```sh
(
  set -eu
  umask 077
  scratch=$(mktemp -d)
  trap 'rm -rf "$scratch"' EXIT
  export TMPDIR="$scratch"
  GOFLAGS=-p=2 GOMAXPROCS=2 LAZYDB_TEST_CLIENTS=100 \
    go test ./internal/cli -run '^TestClientIsolationInventory$' \
      -count=1 -parallel=1 -timeout=90s -v
)
```

Expect a pass with 100 alias selections, catalog checks and masked previews.
The output includes aggregate batch and workspace checks. Failures identify
the check without printing rows, SQL, receipts or terminal contents.
The test creates a temporary home and configuration. All targets are
disposable SQLite files. It uses no network database, real keyring, clipboard
or interactive terminal. Go cleans up the test directories on return or
failure. The shell removes the private parent on exit. After an unhandled
kill, remove only the scratch directory created for that run.

### What the exercise checks

1. Each client has one saved profile. Every SQLite file has the same
   basename in a separate directory. Profiles are stored in reverse client
   order. Each workspace reuses the alias `live`, query label `Local order`
   and `orders` report labeled `Sales`. The shared `Detail` label references
   a different report for each client. The remembered profile and
   `LAZYDB_DSN` point at different valid fixtures. The bare alias must fail.
2. For every qualified alias, `describe` must return the owner's distinct
   catalog column. A one-row preview must match every expected cell. The
   seven bits of the one-based client number select a unique nonempty set
   of required masks. A Unicode owner marker always remains visible.
3. A single batch worker visits four selected profiles in order. Production
   requires an explicit target and opt-in. Temporarily moving the second
   database forces one connection failure. After restoration, the retry
   must skip all three successes. Both manifests, target directories,
   receipt mask indexes and CSV records are checked again.
4. Two individual exports opt into receipt history. Searching by saved
   profile must find only the matching masks and file path. A third profile
   must have no receipt.
5. The [browser exercise](../internal/cli/client_inventory_browser_test.go)
   drives the same inventory through Bubble Tea messages. It opens the
   client picker, rejects insertion from an inactive client, switches tabs
   and checks drafts and results at 32 × 12 and 100 × 28 with reduced motion.
   Cancelling a production review must leave history empty. Reopening the
   other profiles by saved name must restore only their own SQL history.
6. Renaming the first client through the manager pins its open tab. The old
   alias must fail. The new alias must retain the correct catalog and masks
   and start with empty SQL history on the same database.

This is a sequential isolation check. Only representative profiles enter
the batch and terminal scenarios. It does not benchmark simultaneous
connections or test database role permissions.

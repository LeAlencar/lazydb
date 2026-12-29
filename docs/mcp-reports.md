# Run approved reports over MCP

A trusted operator chooses the [saved profile and tools](mcp-policy.md),
[SQL templates](report-templates.md), masks and output directory. The client
can supply typed values and receive a receipt. No report tools are enabled
by default. Each needs a separate grant, even in `reports-only` mode.

For [multi-profile discovery](mcp-discovery.md), include `connection` in
every report call. Each profile has its own masks, limits, output directory
and running report. The examples below use one fixed profile.

## Try a reports-only session

Run this Linux example in a new shell. It creates an isolated profile for the
in-memory demo and writes only to a new temporary directory.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
export LAZYDB_REPORT_DEMO=demo:
lazydb connections add reader --env LAZYDB_REPORT_DEMO
mkdir -m 700 "$XDG_CONFIG_HOME/lazydb/reports" "$XDG_CONFIG_HOME/output"
cat > "$XDG_CONFIG_HOME/lazydb/reports/orders.sql" <<'SQL'
SELECT id, customer_id, total
FROM orders
WHERE status = {{status:text}} AND total >= {{minimum:int}}
ORDER BY id
SQL
cat > "$XDG_CONFIG_HOME/assistant.toml" <<TOML
profile = "reader"
mode = "reports-only"
tools = ["list_reports", "describe_report", "run_report"]
reports = ["orders"]
expires_at = "$(date -u -d '+30 minutes' +%Y-%m-%dT%H:%M:%SZ)"

[limits]
timeout_ms = 5000
max_rows = 10
max_bytes = 65536

[output]
directory = "$XDG_CONFIG_HOME/output"
formats = ["csv", "html"]
max_rows = 2
max_bytes = 1048576

[[output.masks]]
report = "orders"
columns = ["customer_id"]
TOML
lazydb mcp --policy "$XDG_CONFIG_HOME/assistant.toml" --timeout 15s
```

This grant expires 30 minutes after the shell writes the file. Its
[execution limits](mcp-policy.md#set-an-expiry-and-execution-limits) allow
five seconds per call and 65,536 bytes for the files and receipt together.
The stricter `[output]` row limit keeps each file to two rows.

The server waits for an [MCP client](mcp.md) over stdio. To let a client
launch it, use the same environment and supply the absolute policy path.
Try these calls in order.

| Tool | Arguments | Result |
| --- | --- | --- |
| `list_reports` | `{}` | `{"reports":["orders"]}` |
| `describe_report` | `{"name":"orders"}` | Required names and types, in order of first use |
| `run_report` | `{"name":"orders","params":["status=paid","minimum=50"]}` | Two masked files, two rows each, with more rows available |

The last response looks like this. File IDs change on every run.

```json
{
  "files": ["TGVUVNO7SFHAWNU7IFMOVVJGCI.csv", "TGVUVNO7SFHAWNU7IFMOVVJGCI.html"],
  "row_count": 2,
  "truncated": true,
  "metadata": {
    "scope": "query_result",
    "completeness": "incomplete",
    "limit": 2,
    "max_bytes": 1048576,
    "output_truncated": true,
    "masked_columns": [1]
  }
}
```

The operator can locate these filenames inside the configured directory.
Wait for a successful receipt before using any file. The server does not
provide a download tool. The [receipt metadata](receipts.md) shows the
policy bounds and confirms that the second column was masked in both files.
Neither the text nor the structured receipt includes column labels, SQL,
parameters, row values or a directory path.
For [receipt recovery](mcp-export-recovery.md), include a unique
`request_id` before starting the export. After a lost response, repeat
the same inputs with `recover_only: true`.

## Operator controls

- Add 1–32 exact report names without extensions. Only approved definitions
  are loaded, once at startup. Missing or invalid templates prevent startup.
  Restart after a reviewed change. Use one read-only statement starting with
  `SELECT`, `WITH` or `VALUES`, subject to the driver's restrictions. Keep
  comments after the first keyword. Use a restricted role and approved views.
  A policy catalog filter applies to metadata tools. It cannot constrain
  the SQL in a template.
- The client must supply each required `NAME=VALUE` once. Omit `params`
  for reports without parameters. The [template binder](report-templates.md)
  checks `text`, `int`, `bool`, `date` and `month` and sends values separately
  to the driver. Clients cannot supply SQL, profiles, paths, formats, limits
  or masks. For discovery only, omit `run_report` and all output settings.
- With `run_report`, configure an existing private directory with a clean
  absolute path. The final component cannot be a symlink. Use mode `0700`
  on Unix. On Windows, restrict directory access with ACLs. The server keeps
  the directory open and creates new files exclusively, requesting mode
  `0600`. Choose one or more of `csv`, `html` and `xlsx`. For CSV, import
  values as text to avoid spreadsheet formula evaluation.
- Provide one `[[output.masks]]` entry per approved report with at least
  one required column. The server also applies the profile's
  [required report masks](masking.md#require-masks-on-a-saved-profile)
  at startup. Restart the session after changing either set of masks.
  The [masking rules](masking.md) apply to every format
  and every matching label, including duplicates. Missing labels fail even
  on an empty result. Review the unmasked columns and restrict who can read
  the output. Protect the launcher, profile, template and policy files.
- Set `max_rows` from 1 to 1,000,000 per file and `max_bytes` from 1 to
  268,435,456 across all encoded files in a run. The row limit produces
  a receipt with truncation when another row exists. Exceeding the byte
  budget fails the entire run. A session runs one report at a time. Each
  call has its own `--timeout` (default 15 seconds).
- Grant expiry, [cancellation and shutdown](#cancellation-and-shutdown),
  timeouts and write or query failures trigger cleanup of the files created
  for that run.
  Keep a retention policy or disk quota for successful exports. These limits
  do not bound the database's scan cost, the size of a single decoded row or
  the number of calls over the session.

## Cancellation and shutdown

Cancelling a request or reaching the tool deadline leaves the session open.
The deadline returns a `timeout` tool error. Server shutdown ends the session.
In all three cases, lazydb signals the database to stop. Cleanup runs when
the query returns, so a client can finish cancelling before the files disappear.
The timeout cannot guarantee when a driver will stop executing SQL.
See [interrupted reports](receipts.md#interrupted-reports) for policy expiry,
connection failures and how to handle a missing receipt.

During [#167](https://github.com/LeAlencar/lazydb/issues/167), a stack dump
about 172 seconds into a race test showed SQLite still in `sqlite3_step` for
a billion-row aggregate. The test requested shutdown as soon as the files
appeared. The exporter reserves those files before it starts the query.
The dump does not establish why execution continued past the five-second
deadline or whether SQLite received the interrupt.

The [regression test](../internal/mcpserver/report_cancellation_test.go)
pauses SQLite on the first of seven demo orders. It checks that the aggregate
stops before the second row, the partial files disappear and the workers exit.
This exposed a separate issue in the demo. An interrupted connection could
be replaced with an empty database with `query_only` off. The demo now loads
its data and enables read-only mode on every new connection.

Run the focused checks with the race detector and a wall-clock limit.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -race -timeout 45s -count=1 \
  -run '^(TestReportCancellation|TestDemoReplacementConnection)$' ./internal/db ./internal/mcpserver
```

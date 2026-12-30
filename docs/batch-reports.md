# Run a saved report for several clients

Use `lazydb batch report` to export one reviewed [template](report-templates.md)
or [preset](report-presets.md) on explicitly selected saved profiles.
Each query runs read-only on its own connection. The results have separate
files, [masks](masking.md) and [receipts](receipts.md). There is no shared
database snapshot.

For a complete verified ZIP per profile, see [batch deliver](batch-deliver.md).

## Try CSV, HTML and a retry

This Unix shell example needs Python 3 with SQLite. It creates two synthetic
clients in a temporary configuration and deliberately leaves the South URL
unset for the first run. North finishes successfully. After fixing South,
the retry leaves North's files in place.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  export HOME="$work" XDG_CONFIG_HOME="$work/config"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR SOUTH_BATCH_URL
  cfg=$(lazydb config path --format table)
  reports="$(dirname "$cfg")/reports"
  mkdir -p "$reports" "$work/exports"
  python3 - "$work" <<'PY'
import pathlib, sqlite3, sys
for client, amount in [('north', 12), ('south', 34)]:
    with sqlite3.connect(pathlib.Path(sys.argv[1]) / (client + '.db')) as db:
        db.execute('CREATE TABLE sales(period TEXT, email TEXT, amount INT)')
        db.execute('INSERT INTO sales VALUES (?, ?, ?)',
                   ('2026-01', client + '@example.test', amount))
PY
  export NORTH_BATCH_URL="sqlite:$work/north.db"
  cat > "$cfg" <<'JSON'
{
  "active_conn_index": -1,
  "connections": [
    {"name":"north-dev","env":"NORTH_BATCH_URL","required_report_masks":{"sales":["email"]}},
    {"name":"south-dev","env":"SOUTH_BATCH_URL","required_report_masks":{"sales":["email"]}}
  ],
  "clients": [
    {"name":"north","profiles":["north-dev"]},
    {"name":"south","profiles":["south-dev"],"aliases":{"sales":"south-dev"}}
  ]
}
JSON
  cat > "$reports/sales.sql" <<'SQL'
SELECT email, amount FROM sales WHERE period = {{month:month}}
SQL
  lazydb clients --json
  lazydb report describe sales --json
  export_sales() {
    lazydb batch report sales --clients north,south --param month=2026-01 \
      --output-dir "$work/exports" --output-format csv --output-format html \
      --concurrency 2 --json "$@"
  }
  export_sales --dry-run
  if export_sales > "$work/first.json"; then
    exit 1
  else
    test "$?" -eq 1
  fi
  cat "$work/first.json"
  manifest=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["manifest"])' < "$work/first.json")
  export SOUTH_BATCH_URL="sqlite:$work/south.db"
  export_sales --retry-failed "$manifest"
  printf 'Inspect the files under %s/exports\n' "$work"
)
```

The first run prints a diagnostic on stderr and returns status 1. Its JSON
on stdout lists `north-dev` as `succeeded` and `south-dev` as `failed` at
stage `profile`. The retry lists North as `skipped` and South as `succeeded`.
Each successful `receipt` has a row count of 1, `metadata.masked_columns`
of `[0]` and `metadata.completeness` of `complete`. Both formats show
`[REDACTED]` and the corresponding amount, 12 or 34.

## Select and review

Use [`batch check NAME`](batch-check.md) for a separate live check of declared
source columns and types before export. It reads catalog metadata only.

- Run `lazydb help batch report --json` for flags, constraints and the result
  schema. `--dry-run` checks local definitions, typed arguments, profile
  ownership, production flags, output options and mask counts. It does not
  resolve credentials, open databases, check destination availability,
  validate SQL against an engine, match columns, write files or log an audit event.
- Use `--clients north,south` for exact [client names](clients.md) with a
  single non-production profile each. For multiple environments or names
  with commas, use repeated selectors such as
  `--target north-dev --target south/sales`. A target can also be a saved
  profile without a client. The receipt lists clients first, then explicit
  targets, in selection order regardless of completion order.
- Production profiles require both `--target PROFILE` (or its qualified
  alias) and `--allow-production`, including during planning and retries.
  Mark every production profile. A client list never chooses a production
  profile. The remembered connection and ambient `LAZYDB_DSN` are ignored.
- Select up to 256 distinct profiles. Duplicate aliases for one profile,
  ambiguous names and invalid assignments fail before any query or export.
  Use a regular config file with unique, recognized fields. Profile identity
  is the saved name. Check the actual database and privileges for each
  profile before sending its files to a client.
- Supply one `--param NAME=VALUE` per required parameter. Use one
  `--output-format` per format from `csv`, `pdf`, `html`, `xlsx` and
  `parquet`. With `--preset NAME`, omit the template name and format flags.
  The preset supplies its own formats, defaults, masks and optional theme.
  For example, a preset named `monthly` for the template above can run with
  `lazydb batch report --preset monthly --target north-dev --target south/sales --param month=2026-01 --output-dir exports --json`.
  Profile masks always apply to the underlying template. Extra `--mask`
  flags add columns. A missing label fails only that target.
- HTML uses each client's [default theme](report-themes.md#set-a-client-default).
  A preset theme replaces all client themes. An explicit `--report-theme FILE`
  wins over both for the whole batch. Planning validates selected assets
  before any target opens. Retries reread the themes for targets being retried.
  Review the files and repeat any explicit override.

## Read results and retry

The default concurrency is 1. Set `--concurrency` from 1 through 8 and a
positive `--timeout` up to 1h (default 15s) per target, including setup.
Queue time is excluded. An OS keyring prompt can outlast a deadline and
a late result is discarded. Each target streams all rows unless capped by
`--limit`. By default a truncated export succeeds with `metadata.completeness` set
to `incomplete`. Inspect the receipt before sharing files.

Add [`--require-complete`](receipts.md#require-a-complete-export) to discard
all formats for a truncated target. The batch exits with status 1 and marks
that target `failed` at stage `export` with `error_code` of `export_incomplete`
and no receipt. Successful targets keep their files. The plan, result and
manifest include `"require_complete":true` when enabled. Repeat the same
setting and row cap with `--retry-failed`. To change the cap, start a new
batch selecting just the affected profiles.

Use a trusted existing `--output-dir`. Each run creates a fresh
`batch-…` directory, a private `manifest.json` and a numbered subdirectory
per completed target. Directories use mode 0700 and files 0600 on Unix.
On Windows, restrict the parent directory's permissions. Use
`targets[].receipt.files` to associate generated filenames with profiles.
The manifest contains the receipts, public names, paths and a digest of the
preset and command-line mask selectors. It omits credentials, SQL, argument
values and rows. Keep sensitive values out of names, paths and shell history.
Only the operator CLI exposes this command.

Interactive runs show progress on the terminal. With `--json`, read stdout
even on status 1. Inspect `succeeded`, `failed` and each target's `status`,
`stage` and `error_code`. A failing target discards its unfinished files.
**Ctrl+C** cancels active and queued work and preserves completed files.
The manifest is finalized after workers stop. A forced process kill or
storage failure can prevent finalization. See [batch recovery](export-recovery.md#multi-client-batch)
before using files from an interrupted run. Invalid selections and options
return status 2.

Repeat the original command with `--retry-failed FILE` using the latest
private manifest (a regular file up to 16 MiB). You can select a subset
of the original profiles.
A retry runs only `failed` and `cancelled` items, always in a new directory.
A selection with no failures is rejected. Repeat the report or preset,
formats and masks in the same order, row limit and typed values. Review
the current SQL, defaults and values yourself. They are read again and
the manifest cannot verify that they stayed the same. Ownership and
production flags must still match. The current required profile masks apply.

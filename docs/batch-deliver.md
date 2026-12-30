# Prepare a verified ZIP for each client

Use `lazydb batch deliver` to run one [saved report](report-templates.md)
on explicit saved profiles. Each successful profile gets a complete
[verified ZIP](report-deliver.md#check-the-receipt-before-sharing) and a
separate private receipt. All files stay local. Use
[batch report](batch-reports.md) for loose documents or presets.

## Try two clients and a retry

This Linux example requires Python 3 with SQLite. It uses temporary
configuration, different databases and separate HTML themes. South's
connection variable is intentionally unset for the first run. The script
expects exit 1, fixes South and verifies both deliveries.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  export HOME="$work" XDG_CONFIG_HOME="$work/config"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR SOUTH_SALES_URL
  lazydb help --brief --json > "$work/commands.json"
  lazydb help batch deliver --json > "$work/help.json"
  cfg=$(lazydb config path --format table)
  reports="$(dirname "$cfg")/reports"
  mkdir -p "$reports" "$work/exports"
  python3 - "$work" "$reports" <<'PY'
import json, pathlib, sqlite3, sys
work, reports = map(pathlib.Path, sys.argv[1:])
for name, amount in [('north', 12), ('south', 34)]:
    with sqlite3.connect(work / (name + '.db')) as db:
        db.execute('CREATE TABLE sales(period TEXT, email TEXT, amount INT)')
        db.execute('INSERT INTO sales VALUES (?, ?, ?)',
                   ('2026-01', name + '@example.test', amount))
    (reports / (name + '.json')).write_text(json.dumps({
        'version': 1, 'brand': name.title() + ' Store'}))
PY
  cat > "$cfg" <<'JSON'
{
  "active_conn_index": -1,
  "connections": [
    {"name":"north-dev","env":"NORTH_SALES_URL","required_report_masks":{"sales":["email"]}},
    {"name":"south-dev","env":"SOUTH_SALES_URL","required_report_masks":{"sales":["email"]}}
  ],
  "clients": [
    {"name":"north","profiles":["north-dev"],"report_theme":"north.json"},
    {"name":"south","profiles":["south-dev"],"report_theme":"south.json"}
  ]
}
JSON
  cat > "$reports/sales.sql" <<'SQL'
SELECT email, amount FROM sales WHERE period = {{month:month}}
SQL
  export NORTH_SALES_URL="sqlite:$work/north.db"
  deliver_sales() {
    lazydb batch deliver sales --clients north,south --param month=2026-01 \
      --output-dir "$work/exports" --output-format csv --output-format html \
      --require-mask 0 --json "$@"
  }
  deliver_sales --dry-run > "$work/plan.json"
  if deliver_sales > "$work/first.json"; then
    exit 1
  else
    test "$?" -eq 1
  fi
  manifest=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["manifest"])' < "$work/first.json")
  export SOUTH_SALES_URL="sqlite:$work/south.db"
  deliver_sales --retry-failed "$manifest" > "$work/retry.json"
  python3 - "$work" <<'PY'
import hashlib, json, pathlib, sys, zipfile
work = pathlib.Path(sys.argv[1])
first, retry = [json.loads((work / f'{run}.json').read_text())['targets']
                for run in ('first', 'retry')]
assert [t['status'] for t in first] == ['succeeded', 'failed']
assert [t['status'] for t in retry] == ['skipped', 'succeeded']
for item, brand, amount in [(first[0], 'North Store', '12'), (retry[1], 'South Store', '34')]:
    r = json.loads(pathlib.Path(item['receipt_path']).read_text())
    assert r == item['delivery'] and r['verified'] and not r['truncated']
    assert r['metadata']['masked_columns'] == [0] and r['row_count'] == 1
    assert hashlib.sha256(pathlib.Path(r['zip']).read_bytes()).hexdigest() == r['sha256']
    with zipfile.ZipFile(r['zip']) as z:
        assert sorted(z.namelist()) == ['inventory.json','report.csv','report.html','summary.txt']
        assert brand in z.read('report.html').decode()
        assert z.read('report.csv').decode().splitlines()[1] == f'"[REDACTED]","{amount}"'
        assert all(b'@example.test' not in z.read(name) for name in z.namelist())
    print(item['client'], 'verified')
PY
  printf 'Review the two runs under %s/exports\n' "$work"
)
```

## Plan and run

- Use [batch selection](batch-reports.md#select-and-review) for up to 256
  distinct profiles. Choose single-profile non-production clients with
  `--clients north,south` or repeat `--target PROFILE` or
  `--target CLIENT/ALIAS`. Production always requires an explicit
  `--target` and `--allow-production`, including on retries and plans.
  Duplicate profiles are rejected, even through different aliases.
- Supply each typed `--param NAME=VALUE` once. All targets use the same
  reviewed arguments on independent read-only connections. Use separate
  commands if clients need different values. Repeat `--output-format`
  once per document from `csv`, `html`, `pdf`, `xlsx` and `parquet`.
  Use an existing trusted local `--output-dir` without links or `..`.
- Each profile's [required masks](masking.md) apply. `--mask LABEL` adds
  labels to every target. `--require-mask INDEX` checks a zero-based
  position without applying a mask. Missing labels or positions fail
  that target. HTML uses each client's [theme](report-themes.md).
  An explicit `--report-theme FILE` replaces **every** client theme.
- `--dry-run` validates the selection, typed bindings, masks' syntax,
  themes and output options offline. It cannot check credentials, SQL,
  column matches, completeness or destination availability. It writes
  no files or audit events. Remove it to run with one worker by default.
  `--concurrency` accepts 1 through 8. The per-target `--timeout` covers
  connection setup through packaging, defaults to 15s and allows up to 1h.
- Delivery always requires complete results. By default the export
  streams all returned rows. If a `--limit` cap omits rows, that target
  fails with `export_incomplete`. SQL filters and SQL limits still apply.

## Review and retry

Each run creates a fresh `batch-…` directory with a private `manifest.json`.
Each success has its own `target-001/report.zip` and `target-001/receipt.json`
or another numbered directory. On Unix directories use mode 0700 and
files 0600. Restrict access to the parent directory on Windows. Keep
stdout, manifests, receipts and the retry key private.

Read `targets` in selection order even on exit 1. Match the client and
profile to `delivery.zip` and `receipt_path`. Check `delivery.verified`,
`row_count`, `metadata.completeness`, `metadata.masked_columns` and the ZIP's
`sha256`. Each ZIP contains only its own documents, summary and inventory.
The ZIP is unencrypted. Review the actual contents and recipient before
sharing. Status 2 indicates invalid arguments or selections.

On failure or **Ctrl+C**, successful files remain. The `failed` count
includes cancellations. Check each `status`, `stage` and `error_code`.
Repeat the original command with `--retry-failed MANIFEST` using the
latest trusted delivery manifest. You may explicitly select a subset.
Only `failed` and `cancelled` targets run. A retry reads fresh data and
creates new paths. Keep earlier manifests to locate skipped successes.
See [batch recovery](export-recovery.md#multi-client-batch) if the
manifest is missing or incomplete.

The first live run creates a private `batch-deliver.key` beside
`config.json`. Retry checks use that key and the manifest to compare
the template bytes, bound values, formats, cap, saved profile settings,
ownership, masks, required positions and selected HTML theme including
the logo. No SQL, argument values or resolved credentials are stored in
the manifest. Check the database behind each profile yourself. An
environment variable or secret provider can point to a different database
without changing the saved settings. If inputs change or the key is lost,
review and start a fresh batch for the affected profiles.

# Check a saved report against client catalogs

Run `lazydb batch check sales --clients north,south --json` before a
[multi-client delivery](batch-reports.md). This explicitly opens the selected
profiles read-only to check declared source columns. It never runs the report,
prepares its SQL against the server, counts records or samples application rows.
Use `batch report --dry-run` separately to review bindings, masks and formats
offline. Planning and delivery ignore the declaration file.

## Try a missing column

This Unix shell example needs Python 3 with SQLite. It creates two empty
databases and a temporary configuration. South is missing the amount column.
The check needs no month argument, even though the report does.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  export HOME="$work" XDG_CONFIG_HOME="$work/config"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR
  python3 - "$work" <<'PY'
import pathlib, sqlite3, sys
for client, fields in [('north', 'period TEXT, amount INT'), ('south', 'period TEXT')]:
    with sqlite3.connect(pathlib.Path(sys.argv[1]) / (client + '.db')) as db:
        db.execute('CREATE TABLE sales(' + fields + ')')
PY
  for client in north south; do
    lazydb connections add "$client-dev" --sqlite "$work/$client.db"
    lazydb clients add "$client" --profile "$client-dev"
  done
  reports="$(dirname "$(lazydb config path --format table)")/reports"
  mkdir -p "$reports"
  cat > "$reports/sales.sql" <<'SQL'
SELECT amount FROM sales WHERE period = {{month:month}}
SQL
  cat > "$reports/sales.requirements.toml" <<'TOML'
[[require]]
schema = "main"
table = "sales"
column = "period"

[[require]]
schema = "main"
table = "sales"
column = "amount"
type = "INT"
TOML
  lazydb batch report sales --clients north,south --param month=2026-01 \
    --output-dir "$work" --output-format csv --dry-run --json
  if lazydb batch check sales --clients north,south --format table; then
    exit 1
  else
    test "$?" -eq 1
  fi
  lazydb batch check sales --target north-dev --json
)
```

Both clients pass offline planning. The live table shows `north-dev` as
`compatible` and `south-dev` as `incompatible` with
`missing_column · main · sales · amount`. The final check selects just
North and exits 0. Neither command creates exports.

## Declare what the report needs

Keep a regular UTF-8 `reports/NAME.requirements.toml` file beside the reviewed
[`NAME.sql` template](report-templates.md). The limit is 64 KiB and 1–256
distinct `[[require]]` entries. Each entry requires the strings `schema`,
`table` and `column`. Only `type` is optional. Use nonblank text without
control characters. Unknown fields, duplicate columns and symlinks are rejected.

Copy exact spellings from `schemas`, `tables` and `describe`, including case,
spaces and type modifiers. Views in the visible catalog count as tables.
Use the source column name even if the SQL assigns it a different result label.
Type comparison is literal. Omit `type` when different engine spellings are
acceptable. Declarations are independent of the SQL and can go stale.

## Interpret the result

Use the [batch selectors and production rules](batch-reports.md#select-and-review).
The same 256-profile maximum, `--concurrency` (1–8, default 1) and per-target
`--timeout` (default 15s, maximum 1h) apply. Use the underlying report name for
a preset. The check takes no parameters, masks, retry manifest or output paths.

Read stdout even on exit 1. JSON includes counts and ordered `targets` with
`status` and `reasons`. Each reason has a `code` and, where relevant, declared
identifiers or a safe `error_code`. Keep report, profile and object names
suitable for display. SQL, defaults, raw driver errors and credentials are omitted.

- `compatible` means every declared requirement matched the visible catalog.
- `incompatible` indicates a missing schema, table or column, or a different
  declared type. A role can hide objects without a permission error. Check
  visibility before attributing a missing object to schema drift.
- `unknown` means the check could not establish compatibility. Examples include
  unsupported or incomplete metadata, missing type information for a typed
  requirement, permission errors, unavailable profiles, timeout and cancellation.
  A failed catalog read stops that target. Cancelled queued targets stay unopened.

Exit 0 requires all targets to be compatible. Invalid declarations, options
and selections exit 2. Use `lazydb help batch check --json` for the result schema.
A match says nothing about undeclared objects, query validity, data access,
mask matches, values or changes after the check. Review those separately.

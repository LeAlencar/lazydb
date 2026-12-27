# Preview a saved report

`report list` and `report describe NAME` work offline. Use them to find a
[saved report](report-templates.md) and check its required parameters.
`report preview NAME` **executes the SQL** and prints a sample. Choose a
profile with `--conn NAME` or supply `--demo`, `--sqlite FILE` or `--dsn URL`
explicitly. A fallback `LAZYDB_DSN` alone cannot select a preview target.
To check parameter bindings and export options offline, use
[`report run NAME --dry-run`](report-dry-run.md).

## Try it with the demo

Use a new template name. The setup below saves one SQL definition beside
your config. The preview creates no files.

```sh
reports="$(dirname "$(lazydb config path --format table)")/reports"
mkdir -p "$reports"
cat > "$reports/preview_orders.sql" <<'SQL'
SELECT id, status, total
FROM orders
WHERE id >= {{first:int}}
ORDER BY id
SQL

lazydb report describe preview_orders --json
lazydb --demo report preview preview_orders --param first=101 \
  --mask status --limit 2 --json
```

```json
{"columns":["id","status","total"],"row_count":2,"rows":[["101","[REDACTED]","92.75"],["102","[REDACTED]","154.25"]],"truncated":true}
```

Use `--format table` for a person. JSON rows follow column order, including
duplicate labels. `row_count` counts only the sample. `truncated` is true
when another row exists. Empty results retain the column names and return
`"rows":[]`.

Preview validates and binds each typed parameter as `report run` does.
[Masks](masking.md) apply to every matching column before display, preserving
SQL NULL. A missing label fails even for zero rows. Unmasked cells appear
on stdout, including any parameter values selected by the SQL.

The default sample is 20 rows. Set `--limit` from 1 to 100. This bounds the
rows displayed. **The database may still scan or sort the full result.**
Use the same read-only account and reviewed SQL as for an export.
`--timeout` covers connection and query work (default 15s). Ctrl+C cancels.

## Export separately

To keep required masks and parameter defaults together, use a
[report preset](report-presets.md) on both commands. For example, pair
`report preview --preset review` with `report run --preset review --output-dir DIR`
and select an explicit target each time.

Preview rejects file and title flags. Repeat the target, parameters and any
extra `--mask` flags when you [run the export](reports.md) with a new file path.
[Required profile masks](masking.md#require-masks-on-a-saved-profile) apply
automatically to both commands for the same saved profile and report.

```sh
lazydb --demo report run preview_orders --param first=101 \
  --mask status --csv orders.csv --json
```

The export streams all matching rows by default. It runs a new query and
shares no snapshot with preview. Data can change between executions.
Use a deterministic `ORDER BY` to make the first rows comparable.

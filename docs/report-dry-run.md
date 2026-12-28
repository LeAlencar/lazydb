# Plan a report offline

Add `--dry-run` to a [report](reports.md) or a [saved report run](report-templates.md).
Keep the intended output options. You can omit the database target.

```sh
lazydb report --dry-run --csv orders.csv --html orders.html \
  --mask email --limit 50 --json 'SELECT id, email FROM customers ORDER BY id'
```

The plan describes what a live run would attempt. No rows were read or files created.

```json
{
  "dry_run": true,
  "source": "sql",
  "destination": "files",
  "formats": ["csv", "html"],
  "limit": 50,
  "mask_count": 1,
  "parameter_count": 0,
  "verified": ["nonempty_sql_input", "output_options", "row_limit", "mask_syntax"],
  "deferred": ["target_resolution", "database_permissions", "sql_syntax",
    "read_only_execution", "result_columns", "destination_availability",
    "write_permissions", "mask_matches"]
}
```

For the [orders template](report-templates.md#create-a-template), check the
parameters and planned formats in a table.

```sh
lazydb report run orders --dry-run --param minimum=50 --param status=paid \
  --output-dir exports --output-format html --output-format csv --format table
```

## What the plan checks

- Direct SQL must be nonempty. Use an argument, `--file` or stdin. For
  templates, lazydb loads the definition, parses the markers and checks
  each required parameter and its type. `parameter_count` counts supplied
  values and [preset defaults](report-presets.md) once per name, even if
  the marker occurs several times.
- `destination` is `files` for explicit paths, `directory` for
  [generated names](report-output-directory.md) or `stdout` for a terminal
  chart. `formats` follows receipt order. Conflicting output options fail
  offline, including two identical paths. Explicit and preset themes and logos
  are read and validated. With `--conn` and no selected theme, HTML plans
  defer `client_report_theme` until profile lookup. Use
  [render with sample rows](report-themes.md#preview-two-clients-offline)
  to preview a client's settings offline.
- `mask_count` counts [mask selectors](masking.md), from presets and flags,
  including repeats. A valid list can still fail to match result columns.
  For named reports with `--conn`, the plan explicitly defers
  `required_profile_masks`. The offline count excludes those labels because
  the planner never opens the profile.
- `limit` is the effective row cap. Omit `--limit` for an unlimited export,
  shown as zero in JSON. [Charts](charts.md) default to 200 rows and add a
  `chart` field with the requested type. As with a live run, include an HTML
  destination when combining `--chart` and `--json`.

## What needs execution

A dry run skips profile lookup, keyring and connection environment variables
(including `LAZYDB_DSN`), SSH, database access and [audit logging](audit.md).
It never inspects destinations, generates filenames or reserves files.
Directory existence, path collisions on disk and write permissions are
checked when you export. SQL syntax, read-only enforcement, database
permissions, result columns and chart data also depend on execution.

Use [`report preview NAME`](report-preview.md) with an explicit target to
**execute** a saved query and see a bounded sample. To create files, review
the SQL, choose a target and run the export without `--dry-run`.

Plans omit SQL text, paths, target details, template and parameter names,
values, mask labels and titles. Keep secrets out of command arguments, which
can appear in shell history. With `--json` or `--format json`, invalid input
exits with status 2 and writes a [structured error](errors.md) to stderr.

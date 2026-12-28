# Mask columns in a report

Use [`--suggest-masks`](mask-suggestions.md) to review potential CPF, email
and phone columns without printing rows. Accept all with `--mask-suggested`
or choose individual labels with `--mask`.

Supply the **output column names** to `--mask`. Use a comma-separated list
or repeat the flag. Matching ignores case and surrounding whitespace. A
matching label hides every occurrence, including duplicate labels from a JOIN.

```sh
lazydb --demo report --mask name --csv customers.csv --html customers.html --json <<'SQL'
SELECT customer_id, name, city FROM customers ORDER BY customer_id;
SQL
```

In the [JSON receipt](receipts.md), `metadata.masked_columns` is `[1]` for
this example. The second column is masked in both files.

The same flag works on [data supplied by an agent](render.md), with no
database connection. This example prints a table.

```sh
printf '%s\n' '[{"id":7,"cpf":"00000000000","email":"demo@example.org"}]' |
  lazydb render --mask cpf,email --format table
```

- Every selected non-NULL cell becomes `[REDACTED]`, including an empty
  string. SQL NULL and JSON null stay null. Masking runs before each output
  writer and leaves the source rows unchanged.
- If any label is absent, even in an empty result, the command fails.
  No successful receipt or partial files remain. Preview identifies
  the unmatched entry by position. Use a simple alias for a blank label or
  a name containing a comma. There are no wildcards.
- The mask covers cells in named columns only. It does not inspect other
  columns, JSON fields inside a cell, headings, filenames or titles.
  Query results reach the process before masking. Prefer selecting only
  needed columns or using an approved database view for sensitive data.
  Review files before sharing them.

## Require masks on a saved profile

Use `lazydb config path` to locate `config.json`. Add `required_report_masks`
to the relevant object in `connections`. Keep the profile's existing
connection settings. For example, this environment profile always hides
`customer_id` when running the [saved report](report-templates.md) named
`orders`.

```json
{
  "name": "acme",
  "env": "ACME_DATABASE_URL",
  "required_report_masks": {
    "orders": ["customer_id"]
  }
}
```

For example, save this query as `reports/orders.sql` beside the config file.

```sql
SELECT id, customer_id, status FROM orders ORDER BY id
```

Check the configuration, preview two rows and export to fresh file paths.

```sh
lazydb config check --json
lazydb --conn acme report preview orders --limit 2 --json
lazydb --conn acme report run orders --csv orders.csv --html orders.html --json
lazydb --conn acme report run orders --mask status --csv summary.csv --json
```

The preview, CSV and HTML hide every non-NULL `customer_id`. The last CSV
also hides `status`. All formats and charts use the combined masks.
[Saved reports in the browser](browser-reports.md) use the originating
tab's profile for preview and export. A blank **Masks** field keeps all
required masks. Restart the browser after changing the rules.
[Dashboard](dashboards.md) section masks also add to the profile rules.
[Report comparisons](report-compare.md) exclude masked fields before counting
changes or computing totals and reject masked keys and numeric selections.
[MCP](mcp-reports.md) still requires explicit grants and its own masks for
each approved report. The server combines both sets at startup. Restart
it after changing either file.

- Use one key per report without the `.sql` extension. Mask rules match
  report names case-insensitively, including on systems where two template
  filenames differ only in case. Use the spelling from `report list` for
  invocations and MCP grants.
- Supply one output label per array element. Use aliases for labels with
  commas or control characters. Omit the field on profiles without rules.
  `config check` validates the rule syntax offline. Empty rules, duplicate
  report names and nulls are invalid. Check installed names with `report list`.
  Each run checks the actual result labels, even if there are no rows.
- Rules belong to the selected profile and report name. Another profile
  using the same database has its own rules. Direct SQL (including
  `query` and `report -f`), offline rendering, and targets supplied as
  URLs, SQLite paths or `--demo` have no profile masks.

**Use a restricted database role and reviewed views.** Masks run inside
lazydb after the database returns the values. A different query, an extra
alias or an edited template can expose the same data elsewhere. Protect
the configuration, templates and output directory, and review each export
before sharing it.

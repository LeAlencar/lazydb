# Mask columns in a report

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
  No successful receipt or partial files remain. The error identifies
  the unmatched entry by position. Use a simple alias for a blank label or
  a name containing a comma. There are no wildcards.
- The mask covers cells in named columns only. It does not inspect other
  columns, JSON fields inside a cell, headings, filenames or titles.
  Query results reach the process before masking. Prefer selecting only
  needed columns or using an approved database view for sensitive data.
  Review files before sharing them.

# Export a table page or SQL results

Run `lazydb --demo`, press **Ctrl+K** and type `export`. Choose the source
and format, then press **Enter**.

- **Export table page as CSV**, **HTML**, **JSON** or **Markdown** saves the current
  Data page in its loaded order, including filters and sorting. A page
  contains up to 200 rows. Earlier and later pages stay out of the file.
- **Export SQL results as CSV**, **HTML**, **JSON** or **Markdown** saves the last
  result with columns, up to the editor's 1,000-row limit. Editing the SQL
  draft does not rerun it.

Check the source, row count and any **truncated** warning in the prompt.
Enter a new path such as `orders.json` and press **Enter** to save or
**Esc** to cancel. Relative paths start in the directory where you launched
lazydb. The directory must exist. The action selects the format regardless
of the file extension. Existing files and symbolic links are protected.
On Unix, new files request mode `0600`. On Windows, choose a directory
with the permissions you need.

Exports include all loaded columns, even those beyond the edge of the pane.
Scrolling, pinning and terminal width do not affect the stored values.
The export leaves the draft and selection in place. It makes no new query.

For a full result, use [`lazydb report`](reports.md) to stream rows directly to CSV or HTML.

## Choosing a format

**HTML** produces a printable, offline table with row and column counts. A partial result includes a warning.

**JSON** uses the same structure as `lazydb query --json`. Match each row
to `columns` by index, including repeated labels. SQL NULL becomes `null`.
All other values are strings. For example, a result with three columns
named `value` can distinguish missing, empty and literal text.

```json
{"columns":["value","value","value"],"row_count":1,"rows":[[null,"","NULL"]],"truncated":false}
```

For SQL results, `truncated` means the query returned more rows than the
editor loaded. For a table page, it means a later page was available.
The last page can still omit earlier rows.

**CSV** has one header and one record per loaded row. All text fields are
quoted, with embedded double quotes doubled. SQL NULL is an unquoted `\N`.
An empty string is `""`, and literal backslash-N is `"\N"`. Use JSON if
your CSV reader discards quoting before interpreting NULL. Check the prompt
for truncation because the CSV contains no summary row. The separate CLI
command `query --format csv` uses empty fields for both NULL and empty text.

CSV preserves values that spreadsheet programs may interpret as formulas.
When opening data from an unfamiliar source, import columns as text.

**Markdown** escapes table separators, formatting characters and HTML.
A line feed becomes `<br>`. SQL NULL appears as *NULL*, literal NULL as
plain text and empty text as a blank cell. A note follows a truncated
result. Use JSON to retain whitespace exactly across different renderers.

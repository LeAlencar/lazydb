# Compare SQL results in one tab

Press **F11** while editing SQL or browsing results. You can also open **Ctrl+K** and search for **Compare SQL results** or `diff`. Comparison uses the current SQL buffer's [retained results](result-history.md#retention-and-privacy). It runs no SQL and saves no rows or comparison files. Wait for a running query to finish. Results marked **live only** are unavailable.

For SQL line changes alongside the rows, press **d** in either result picker to [compare drafts and retained executions](compare-drafts.md) across this tab’s buffers.

## Try it in the demo

Run `lazydb --demo`, press **:** and **Ctrl+R**, then run each statement separately with [F6](statements.md).

```sql
SELECT 1 AS id, NULL AS note UNION ALL SELECT 2, 'old';
SELECT 'NULL' AS note, 1 AS id UNION ALL SELECT '', 3;
```

1. Press **F11**. The two newest results are highlighted in turn. Use **↑↓** to pick a different result or **V** to inspect its SQL. Press **Enter** to choose **Before**, then **Enter** to choose **After**.
2. Highlight `id`, press **Space** to mark it and **Enter** to compare. For a composite key, mark each column before pressing **Enter**.
3. Row 1 changed from SQL `NULL` to the text `"NULL"`. Press **→** to see the removal of row 2, then **→** again to see the addition of row 3 with empty text `""`.

Use **←→** or **h/l** to change rows, **Home/End** to jump to the first or last difference, and **↑↓** or **j/k** to move between fields. **Page Up/Down** moves by a screen of fields. At narrow widths, Before and After stack vertically. Press **Enter** to read both full values and **Esc** to close the preview.

**Backspace** returns to key selection, then to the result choices. **Esc** closes the comparison and returns to your original panel, selected cell or open record, and draft.

## Read the comparison

The [keyed diff rules](diff.md#choose-columns-and-input-format) apply to the original results, including columns hidden with F7. Both sides need the same unique, case-sensitive column names in any order. A duplicate key stops comparison and identifies the side and row numbers. Mark another key column to distinguish those rows.

- `#` marks key fields. `~` marks changed rows and fields. `-` and `+` count removed and added rows. `=` counts unchanged rows, which are omitted.
- `<missing>` means the row is absent on that side. Text is quoted, so `"<missing>"`, `"NULL"`, `""` and SQL `NULL` remain distinct.
- **Incomplete** names the truncated side or sides. The browser keeps up to 1,000 rows per result. A key missing from a truncated result may be outside those rows. **? Before only** or **? After only** marks that uncertainty and the other side shows `<unknown>`. Matching keys still compare normally. If no differences appear, that conclusion applies only to the rows shown.

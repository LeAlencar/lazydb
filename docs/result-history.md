# Switch between SQL results

Focus SQL with **:**. Press **F8** for the previous result or **F9** for the next one, either while editing or while browsing rows. **Results 2/3** means you are viewing the second of three results, ordered from oldest to newest. The keys stop at either end.

Switching restores the selected cell, open record and scroll position. It leaves your draft, caret and text selection in place. It never reruns SQL. A new execution adds its result at the end, even if you were looking at an older grid.

Press **F11** to [compare two retained results](compare-results.md) by key without changing the selected grid.

## Try it in the demo

Run `lazydb --demo`, press **:** and **Ctrl+R**, then paste these two statements.

```sql
SELECT name, city FROM customers ORDER BY customer_id;
SELECT id, total FROM orders WHERE customer_id = 2 ORDER BY id;
```

1. Move the caret to the first statement and press **F6**. Press **Ctrl+O** and move to João's city, Belém.
2. Press **Esc** to edit, move to the second statement and press **F6**. Both statements stay in the editor.
3. Press **F8** and **Ctrl+O** to return to Belém. Press **V** to inspect the SQL that produced those rows. Close the preview with **Esc** and press **F9** to see the orders again.

## Which SQL and which rows?

- **V** while browsing or **Ctrl+K → Show SQL for current result** shows the exact SQL sent for that execution. Press **y** in the preview to copy it. [F6](statements.md) sends the selection or current statement. **F5** and **Ctrl+Enter** send the whole draft. Editing while a query runs does not change its recorded SQL.
- **y** in the grid copies the selected cell. [Export SQL results](exports.md) uses the displayed result and preserves NULLs. Choose visible fields in display order or all fields in source order. **Truncated** means more rows existed beyond the 1,000 displayed. The default snapshot saves only the loaded rows. For an eligible read, press **F2** in the export dialog to review and rerun that result's original SQL for all rows.
- While a query runs, [partial rows](progressive.md) can be browsed and copied. Switching and SQL result exports wait for completion. A failure, timeout or **Ctrl+X** cancellation discards partial rows and shows the outcome. Press **F8** to return to the last successful result. Cancellation cannot guarantee a write was rolled back.
- Results with columns count even when empty. A command without columns shows its completion message and takes no history slot.

## Retention and privacy

Each [SQL buffer](sql-buffers.md) keeps up to **8 results** within an estimated **16 MiB** total, including the selected result. The estimate counts SQL, column names, command text and cell bytes, with allowances for grid and row storage. Lazydb drops the oldest results first. A result larger than the budget is marked **live only**. You can still browse and export it until you switch away or replace it. A running query or a large live result can use additional memory.

Results stay in memory for the current connection and disappear when the buffer closes or the connection changes. Tabs have independent results even on the same database. **Ctrl+P** and **Ctrl+N** recall SQL text for editing. Optional [persistent SQL history](history.md) can save statements to disk. It never saves these result rows.

# Build a report from a table

Open a table or view and choose **Ctrl+K → Report builder**. The builder
uses its loaded catalog and the current driver's identifier quoting. Your
SQL buffer stays in place. Choosing fields reads no rows. Existing page
filters, cell values and sorts stay out of the template.

## Try order totals by status

Start `lazydb --demo` and leave **main.orders** open.

1. Choose **Ctrl+K**, type `builder`, then press **Enter**. In **Columns**
   press **End** and **Right** to include `status` as a value. Move **Up** to
   `total` and press **Right** three times for SUM.
2. Press **Tab** for **Filters**, **Home** for `id` and **Right** twice for
   `>= {{p1:int}}`. Leave the value for the run form.
3. Press **Tab** for **Order**, **Down** twice for `total` and **Left** for
   DESC. Press **Tab** for the offline SQL preview.

```sql
SELECT SUM("total") AS "total",
       "status"
FROM "main"."orders"
WHERE "id" >= {{p1:int}}
GROUP BY "status"
ORDER BY "total" DESC
```

4. Press **Enter** to open the [template editor](report-template-editor.md).
   Name the report `totals`. Use **Ctrl+P** to review the name, typed markers
   and SQL. **Ctrl+Y** creates the file after review.
5. Choose **Ctrl+K → Saved reports → totals** and enter `101`. Press
   **Ctrl+P**, check the target and masks and press **Ctrl+Y** to read a
   sample. Expect three groups, led by paid orders totaling 451.75.
   With the cursor on `total`, press **c** for bars and **c** again for a
   line in result order. **Esc** returns to the grid.

## Change a selection

- Move with **Up/Down**, **PgUp/PgDn** or **Home/End**. Use **Left/Right**
  to cycle each setting. **Tab** advances and **Shift+Tab** goes back with
  selections intact. **Ctrl+P** jumps to SQL preview. Scroll to review long
  names. **Esc** closes without saving. In the editor, **Ctrl+B** returns
  to the preview while the generated SQL is unchanged.
- Select one output per column. With COUNT, SUM, AVG, MIN or MAX, all plain
  values become grouping keys. COUNT counts non-NULL values. Aggregates keep
  the source column label. Multiple outputs and sorts follow catalog order.
- Filters use AND, including on omitted columns. **t** cycles text, int,
  bool, date and month. The marker number follows the catalog position.
  Review the proposed types. Use the editor for custom parameter names,
  casts, joins or multiple conditions on a single column. The database
  checks aggregate and type compatibility when you approve a run.
- Duplicate catalog names and names that cannot be represented exactly in
  the editor are rejected. The template is shared across profiles. Check
  engine syntax and [required masks](masking.md) on the intended target.

## Chart a saved report sample

On any [saved report sample](browser-reports.md), move to a numeric column.
**c** cycles through bar, line and grid. **x** cycles the label column.
Charts require two distinct unique labels and at least one numeric value.
Masked measures, mixed text and non-finite values cannot be plotted.
Labels retain their masks. Use **Up/Down** or **PgUp/PgDn** on short screens.

The chart uses only the approved sample of up to five rows. A truncated
sample is partial. Changing the chart never runs SQL or alters the template.
From the grid, a [full export](browser-reports.md) requires separate approval.

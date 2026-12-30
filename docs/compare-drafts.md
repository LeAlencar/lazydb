# Compare SQL drafts and captured results

In a tab, open **Ctrl+K** and type `drafts`. Choose **Compare SQL drafts**.
You can also press **d** in either [F11 result picker](compare-results.md).
Both paths use a snapshot of this tab. No comparison key runs SQL, changes a
buffer or writes a comparison file. Keep SQL and rows visible only to people
authorized to see them.

## Try it with the demo

Start `lazydb --demo`. Press **:** and **Ctrl+R** to clear the sample
statement. Enter this query and run it with **F5**.

```sql
SELECT id,
  total AS amount
FROM orders
WHERE id <= 102
```

Press **Ctrl+B** then **a** to create a second buffer. Enter this query and
press **F5**.

```sql
SELECT id,
  total + 1 AS amount
FROM orders
WHERE id >= 102
```

1. Open **Compare SQL drafts**. Choose **B1** as Before and **B2** as
   After with **↑/↓** and **Enter**. **V** previews the full highlighted
   SQL before selection. The two versions must be distinct. Their SQL
   can be identical.
2. Look at lines 2 and 4. A minus sign marks a line removed from Before,
   a plus sign marks a line added in After. Unchanged lines show both
   line numbers. **n** and **p** cycle through changed lines. **↑/↓**,
   **Page Up/Down** and **Home/End** move through all lines. **Enter**
   expands the selected line. Press **Esc** to dismiss the preview.
3. Press **r** to compare the captured results. Mark `id` with **Space**
   and press **Enter**. Order 102 changed by one, order 101 disappeared
   from the selection and five orders were added. **←/→** changes rows.
   **↑/↓** changes fields. **Enter** shows the full values. Mark more
   keys for duplicate rows.
4. At 112 columns or wider the SQL appears beside the results. Narrower
   terminals stack the two. **Tab** switches focus between rows and SQL.
   In a short stack this expands the SQL while keeping the result counts
   and truncation warning. **n/p** works from either pane. **Backspace**
   steps back through keys, SQL and versions. **Esc** closes the comparison.
5. Change the second draft without running it. Compare B1 and B2 again.
   B2 now shows **stale**. Choose the earlier B2 run explicitly to review
   the SQL that actually produced its grid.

## What the labels mean

- **B2** is the current text of buffer 2. Its selected grid is eligible when
  its submitted statement matches the draft after the same outer whitespace
  trimming as F5. A result from a different statement or selection is
  **stale**. Switching buffers or viewing history never fetches missing rows.
- **B2#1** is the oldest [retained execution](result-history.md) in buffer
  2. The numbers refer to the snapshot taken when you opened this view.
  Choose two runs of identical SQL to compare their results independently.
  Results in other connection tabs stay separate.
- **H1**, **H2** and so on are available after **H** loads the active
  connection's [saved history](history.md), newest first. This option
  requires history enabled. It never saves SQL or rows. Saved statements
  have no execution identifier or rows, so they show **missing** even if
  a retained run has the same text. Choose that run to use its rows.
- **Missing**, **pending**, **partial** and **live only** results allow SQL
  review only. Reopen the comparison after an in-flight query finishes to
  take a fresh snapshot. **Truncated** results can be compared with the
  usual [incomplete result rules](compare-results.md#read-the-comparison).
  A key absent from a partial sample may be outside the captured rows.
  Empty completed results with columns are eligible.

The line comparison preserves whitespace, including tabs and final line
breaks. It compares the original text and escapes terminal controls for
display. Repeated identical lines can have more than one valid alignment.

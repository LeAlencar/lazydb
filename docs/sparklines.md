# Sparklines in a grid

Start `lazydb --demo`. In the **Data** tab, press **l** twice to select
`total`. Press **Ctrl+K**, type `sparkline`, press **Enter**, then choose
`id` and press **Enter**. Move down with **j**. The brackets follow the
current row and the cell still shows its original value. Use **Ctrl+K**
and **Hide sparkline** to remove the chart.

For SQL results, press **:** in the demo, **Ctrl+R** to clear the draft,
then run this example with **F5**.

```sql
SELECT id, total FROM orders ORDER BY id
```

Press **Ctrl+O** to browse, move right to `total` and choose the same
sparkline. Choose an order key that makes sense for your series. Lazydb
checks the displayed sample for strictly ascending or descending numbers,
ISO dates (`YYYY-MM-DD`), SQL timestamps or RFC 3339 timestamps. A missing
key, a tie or a reversal pauses the plot. The chart never sorts rows or
runs a query.

## Reading the chart

- Each mark represents one row in grid order, with equal spacing. The label
  gives the columns, direction and row range within the page or SQL result.
  `p2` means page two. On narrow panes, `#2` means the second source column
  and `r3-7` means rows three through seven.
- The sample follows the cursor and uses at most 48 on-screen rows. Both
  columns must stay on screen. A short pane hides the chart until there's
  room for two data rows and two chart lines. Use **Ctrl+B**, then **z** to zoom.
- The scale runs from the sample minimum to its maximum and changes as you
  scroll. Constant values, including all zeros, share one middle level.
  With `appearance.icons` set to `false`, digits `1` through `8` show the
  levels from low to high. The plot has no animation.
- A dash preserves a gap for a NULL, binary or unsupported value. Numbers
  must fit in 64 bytes of decimal text with an optional exponent from
  −324 to 324. At least two numeric values are needed.
- **Partial** means SQL rows are still arriving. **Truncated** means more
  rows existed beyond the result limit. Copy and [export](exports.md) use
  the original values. A new result or a reloaded table page starts with
  the sparkline off.

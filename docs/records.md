# Compare rows in record view

Press **i** to [inspect one cell](cell-view.md) and search its contents.
Select a cell and press **Enter** to read the row vertically. Press **→**
to see the same field in the next row and **←** to go back. The heading
shows the row within the loaded result or table page, the original field
number and its name. The marker follows the current line as values wrap.

Try this in a terminal without a database.

```sh
printf '%s\n' '{"columns":["id","city","city"],"rows":[[1,"Oslo","東京"],[2,"Porto",null],[3,"Lima",""],[4,"Rome","NULL"]]}' |
  lazydb render --interactive
```

Press **Enter**, type `/city` and press **Enter**. Press **n** for the
second `city` (field **#3**). Step right three times to compare `東京`,
SQL `NULL`, empty text `''` and the literal text `'NULL'`. Press **Enter**
to return to row 4, field 3 in the grid. Press **q** to exit the viewer.

| In an open record | Action |
| --- | --- |
| **← →** or **h l** | Previous or next loaded row. Stop at either end. |
| **↑ ↓** or **k j** | Move one wrapped line, continuing through neighboring fields. |
| **PgUp PgDn**, **Home End** or **g G** | Move a screen at a time or jump to the first or last line of this record. |
| **/**, type or paste, **Enter** | Find a field by part of its name, ignoring case. **Esc** cancels. An empty search clears matches. |
| **n N** | Cycle through matching fields in original order, forward or backward. |
| **Enter** | Return to the grid at the current cell. |

These keys work in table grids, SQL results after **Ctrl+O**, and the
[render](render.md) and [diff](diff.md) terminal viewers. In mouse-enabled
grids, scroll vertically for lines or horizontally for rows. **y** copies
the selected cell in the TUI and render viewer. A render mask still applies
and the grid's cell search resumes when you return.

Record view includes [hidden columns](columns.md) in source order.
Returning from a hidden field selects the last visible column you visited
on the current row. The grid keeps its layout and pin. To change table
pages, return to the grid and use **n** or **p**.

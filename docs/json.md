# Inspect a JSON cell

Select a cell in **Data** or press **Ctrl+O** to browse SQL results and select
a cell there. Press **J** (Shift+J) or choose **Inspect JSON cell** in **Ctrl+K**.
The inspector reads the loaded cell locally. It leaves the query, data and
grid selection unchanged.

## Try it in the demo

Run this query in the SQL editor with **F5**.

```sql
SELECT '{"orders":[{"unit.price":12.50,"note":null}]}' AS details;
```

Press **Ctrl+O**, then **J**. The root `$` starts open. Move down to
`"orders"` with **j** and press **Enter** to expand it. Repeat **j** and
**Enter** on `[0]`, then press **j** to select `"unit.price"`. Press **p** to
copy `$.orders[0]["unit.price"]` or **y** to copy `12.50`.

## Keys

| Key | Action |
| --- | --- |
| **↑** or **k**, **↓** or **j** | Select the previous or next visible value |
| **→** or **l** | Expand a branch or enter its first child if already open |
| **←** or **h** | Collapse an open branch or select the parent |
| **Enter** or **Space** | Toggle the selected object or array |
| **PgUp** or **PgDn** | Move one page through visible values |
| **Home** or **g**, **End** or **G** | Select the first or last visible value |
| **y** | Copy the selected JSON value, including any folded contents |
| **p** | Copy the path shown above the tree |
| **Esc** or **q** | Return to the grid |
| **Ctrl+C** | Quit lazydb |

The tree keeps object members in source order. Collapsing a branch remembers
the folds inside it. Paths start at `$`, use zero-based array indexes and
quote special keys in brackets. Repeated keys appear separately and share
the same path.

Long lines are clipped on screen. Copying a value preserves its original
JSON text, including string quotes, escapes, number precision and whitespace
inside objects and arrays. Separators and whitespace around the selected
value are excluded.

## Supported cells

Use a non-binary cell containing one UTF-8 JSON value. Objects, arrays,
strings, numbers, booleans and JSON `null` all work. SQL NULL has no JSON
value to inspect. The inspector accepts up to 1 MiB per cell, 50,000 values
including the root, and 128 nested objects or arrays.

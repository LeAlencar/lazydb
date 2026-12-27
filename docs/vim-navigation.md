# Vim navigation in grids

Run the read-only demo and press **Ctrl+K**. Type `vim` and choose **Enable Vim navigation**.

```sh
lazydb --demo
```

In **Data**, type `2j` to select order 103. Press **$** to reach its status, then type `/paid` and press **Enter**. The cursor moves to order 104. Press **n** for 106 and **N** to return to 104.

The palette toggle applies to all tabs until you quit. To start with it enabled, add `"vim_navigation": true` at the top level of your configuration. The default is off.

## When a grid has focus

Use these keys in **Data**, **Columns**, **Indexes** or SQL results (**Ctrl+O**). **F1** shows the active shortcuts. The SQL editor, record detail, Links tree, Explorer, dialogs and text fields keep their usual controls.

| Keys | Action |
| --- | --- |
| `h j k l` or arrows | Move left, down, up or right. Prefix with a count, as in `12j` or `3l`. |
| `g` / `G` | First / last loaded row. Both `5g` and `5G` select row 5 on this page. |
| `0` / `$` | First / last displayed column. A zero after another digit extends the count. |
| `/` / `?` | Type a forward / backward search and press **Enter**. **Backspace** removes one character and **Ctrl+U** clears the prompt. |
| `n` / `N` | Repeat in the original / opposite direction. `3n` skips to the third match. |
| `Esc` | Cancel the count or search shown in the footer. |
| `Alt+1` through `Alt+4` | Switch table views. You can also click a view or choose it in **Ctrl+K**. |
| `Ctrl+N` / `Ctrl+P` | Load the next / previous table page. |

Counts stop at 9,999. Movement stops at the edge of the loaded rows or columns. A different command discards the count and runs once. To find tables with **/**, focus the Explorer first.

Search matches literal text without regard to case, up to 256 characters. It starts after the current cell, follows the displayed order and wraps around the loaded page or result. It includes clipped text, honors the visible pin and skips [hidden columns](columns.md). A miss leaves the cursor in place. Leaving the grid or replacing the page or result clears the search.

Custom browser bindings take priority. For example, with `"keybindings": {"pin": "5"}`, **5** pins the column and **Alt+5** enters the digit for a count. Use the same **Alt** prefix for other Vim keys assigned to browser actions.

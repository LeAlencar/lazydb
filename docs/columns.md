# Choose columns in a grid

Press **F7** in a table's **Data** tab or while browsing SQL results with **Ctrl+O**. You can also select **Choose columns** in **Ctrl+K**. The picker opens on the current column and searches the loaded headers, including hidden ones. The number on the right is the original column number so you can distinguish duplicate SQL labels.

Try it in `lazydb --demo`. Press **F7**, type `stat`, press **Ctrl+Left**, then **Enter**. The cursor stays on the same order and `status` moves to the first position. Press **F7**, **Ctrl+R**, **Enter** to restore the original layout.

| Key | Action |
| --- | --- |
| Type or paste | Search by name. Matching ignores case and allows gaps, so `cid` finds `customer_id`. |
| ↑ / ↓, PgUp / PgDn, Home / End | Select a match. |
| Backspace / Ctrl+U | Remove one character / clear the search. |
| Space | Hide or show the highlighted column. Keep at least one visible. |
| ← / → | Move one place. Moving clears the search so you can see the new neighbors. |
| Ctrl+Left / Ctrl+Right | Move to the beginning or end. |
| Ctrl+R | Show every column in its original position. |
| Enter | Apply the layout and jump to the highlighted column if visible. |
| Esc | Discard changes, including a reset. |

To jump to a hidden column, press **Space** to show it before **Enter**. If you apply with a hidden column highlighted, the cursor stays on the original cell when possible. Otherwise it moves to the next visible column or the preceding one at the end. With a mouse, scroll to select, click a checkbox to toggle it, click a name to apply or click outside to cancel.

## What changes

- The layout belongs to the current grid. Paging, refreshing, sorting, filtering and going back with **Backspace** preserve it while the source headers match. A new SQL result starts with all columns visible. You can arrange partial results while rows arrive.
- A diamond marks the table column pinned with **P**. A visible pin stays on the left when space allows. Hiding it suspends the pin until you show it again. Reset leaves the pin and query criteria alone.
- The picker changes only the grid. Copy, edit, sort, filters and relationship lookups still use the original fields. The record view and inspector retain all fields.
- [Exports](exports.md) default to visible fields in F7 order. In the export prompt, **F3** includes all source fields, including hidden ones, and **F4** sets masks for this file.

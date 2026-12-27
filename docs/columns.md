# Choose columns in a grid

Press **F7** in a table's **Data** tab or while browsing SQL results with **Ctrl+O**. You can also select **Choose columns** in **Ctrl+K**. The picker opens on the current column and searches the loaded headers, including hidden ones. The number after `#` is the original column number so you can distinguish duplicate SQL labels.

Try it in `lazydb --demo`. Press **F7**, type `stat`, press **Ctrl+Left**, then **Enter**. The cursor stays on the same order and `status` moves to the first position. Press **F7**, **Ctrl+R**, **Enter** to restore the original layout.

| Key | Action |
| --- | --- |
| Type or paste | Search by name. Matching ignores case and allows gaps, so `cid` finds `customer_id`. |
| ↑ / ↓, PgUp / PgDn, Home / End | Select a match. |
| Backspace / Ctrl+U | Remove one character / clear the search. |
| Space | Hide or show the highlighted column. Keep at least one visible. |
| ← / → | Move one place. Moving clears the search so you can see the new neighbors. |
| Ctrl+Left / Ctrl+Right | Move to the beginning or end. |
| Shift+Left / Shift+Right | Narrow or widen the highlighted field by two terminal cells. |
| Ctrl+A | Return the highlighted field to automatic width. |
| Ctrl+R | Show every column in its original position with automatic widths. Keep the pin. |
| Enter | Apply the layout and jump to the highlighted column if visible. |
| Esc | Discard changes, including a reset. |

To jump to a hidden column, press **Space** to show it before **Enter**. If you apply with a hidden column highlighted, the cursor stays on the original cell when possible. Otherwise it moves to the next visible column or the preceding one at the end. With a mouse, scroll to select, click a checkbox to toggle it, click a name to apply or click outside to cancel.

Manual widths range from 3 to 120 terminal cells. A wide character can occupy two cells. The grid clips columns to the available space and limits a visible pin to a third of the grid. Widening the terminal restores the requested size. To inspect an entire value, press **Enter** in the grid to open the [record](records.md).

## What changes

- The layout belongs to the current grid. Paging, refreshing, sorting, filtering and going back with **Backspace** preserve it while the source headers match. A new SQL result starts with all columns visible. You can arrange partial results while rows arrive.
- A diamond marks the table column pinned with **P**. A visible pin stays on the left when space allows. Hiding it suspends the pin until you show it again.
- The picker changes only the grid. Copy, edit, sort, filters and relationship lookups still use the original fields. The record view and inspector retain all fields.
- [Exports](exports.md) default to visible fields in F7 order. In the export prompt, **F3** includes all source fields, including hidden ones, and **F4** sets masks for this file.

## Remember table layouts

Saving layouts is off by default. Run `lazydb config path` and add `"remember_layouts": true` at the top level of your config. Run `lazydb config check`, restart lazydb and open a table through a saved profile, including with `--conn NAME`.

Applying a change with **F7** or toggling **P** saves the current layout for that profile, database, schema and table. **Ctrl+K** → **Reset table column layout** clears the saved layout and the pin, shows all fields in source order and restores automatic widths. Both resets leave filters and sorting alone. SQL results, the demo and one-off targets such as `--dsn` and `--sqlite` keep their layouts in memory.

Each open tab keeps its own grid. The last change saved for a table becomes the default the next time you open it. Paging, refresh and **Backspace** keep the tab's own layout. A [restored session](sessions.md) uses its own pin, including an unpinned tab, with the saved column arrangement. Enabling sessions or SQL history does not enable layout storage.

Fields match by exact name, including case. Removed fields disappear and new or renamed fields appear at the end, visible and automatically sized. If every visible field disappears, the first remaining field becomes visible. Duplicate or empty names prevent safe matching.

### Storage and privacy

The `layouts` directory beside `config.json` contains one JSON file per customized table. It stores ordered column fingerprints, visibility, pinning and manual widths. It contains no SQL, cell values, filters, credentials or raw names. Fingerprints depend on the profile name, resolved connection and SSH route. Changing these can give you a fresh layout. Someone with file access can test guesses against fingerprints.

Each file is limited to 512 KiB and 4,096 columns. On Unix the directory is created with mode `0700` and files with `0600`. Lazydb refuses symlinks and group or other access. On Windows, protect the config directory with account permissions. A malformed or incompatible file is left untouched. The grid stays usable when saving fails.

Set `remember_layouts` to `false` or remove the option to stop all layout file access. To erase all saved layouts, close lazydb and delete only the `layouts` directory beside your config.

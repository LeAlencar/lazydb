# Named pane layouts

Press **Ctrl+K** and choose **Pane layouts**. Look at the scope and storage
mode above the list. A tab opened through a [client profile](clients.md)
shares presets with the other profiles of that client. The demo, one-off
connections and ungrouped profiles share **Local · no client**. A client
named `Local` still has its own presets. Changing tabs never applies one.

## Arrange and reuse a layout

Drag the explorer and SQL dividers to set their proportions. **Ctrl+B**
then **b** toggles the explorer. **:** opens SQL. **Ctrl+F** expands the
SQL area. In a [split](sql-buffers.md#view-two-buffers), **Ctrl+B** then
**<** or **>** moves the divider and **Ctrl+B** then **v** collapses it.

Focus mode temporarily fills the SQL area with the editor or results. Leaving focus mode restores the previous split and proportions.

In **Pane layouts**, use these controls.

| Key | Effect |
| --- | --- |
| **o** | Place results below or beside the SQL editor |
| **e** | Cycle the editor's share of the SQL area through automatic, 30%, 50% and 70% |
| **i** | Hide or show the record inspector when space permits |
| **s** | Save the current arrangement under a new name. Press **Enter** to accept |
| **↑** / **↓**, **Enter** | Select a preset and apply it to this tab |
| **r** | Enter a new name for the selected preset |
| **d**, **Ctrl+Y** | Confirm removal of the selected preset |
| **0** | Restore the tab's default pane sizes, orientation and visibility. Keep all presets |
| **Esc** | Cancel a name or removal prompt, or close the list |

Orientation, editor size and inspector changes take effect immediately.
Use **s** to keep a new preset. Names are case-sensitive and must fit in
24 terminal cells and 128 UTF-8 bytes. Each scope can have up to 32 presets.
**Ctrl+B** then **r** resets divider positions and the editor share only.

Applying a layout keeps keyboard focus. If necessary, the focused explorer
or SQL area stays visible. A split setting sizes or collapses an existing
pair of buffers. It never opens another buffer. The table and SQL area
share height when there are at least 21 rows. The explorer shares width
from 68 columns. Each SQL buffer needs at least 65 columns for results
beside the editor. Below that width its results stack underneath. Widen
the terminal to return to the saved proportions.

## Try the demo

1. Start `NO_COLOR=1 LAZYDB_REDUCE_MOTION=1 lazydb --demo` at 120×36.
   After the initial demo loads, press **:** then **Ctrl+O**. Move to
   another city and column.
2. Open **Pane layouts**. Press **o**, **e**, **i**, then **s**. Type
   `Review`, press **Enter**, then **0** to return to the default layout.
3. Shrink to 32×12, reopen **Pane layouts** and apply **Review** with
   **Enter**. Widen the terminal again. Check the same city and column
   with results beside the SQL. See the synthetic [compact list](../internal/tui/testdata/layout/32x12-pane-layouts.golden)
   and [wide result](../internal/tui/testdata/layout/96x24-pane-beside.golden).
4. Reopen the list, press **r**, type `Review 2` and press **Enter**.
   Press **d**, then **Esc** to keep it. Repeat with **Ctrl+Y** to remove it.

To check client isolation, use the [two synthetic clients](clients.md#try-two-synthetic-clients).
Save a layout named `Review` with results beside SQL for one client and
another `Review` with results below SQL for the other. Switch between their
tabs. Applying each preset keeps the tab's current profile, guard and data.

## Storage and privacy

By default presets live in memory until you quit. To reuse them across
launches, set the top-level option `"remember_pane_layouts": true` in
`config.json` and restart. Open **Pane layouts** to load them. Startup,
connecting and opening a table never apply a preset automatically.

The private `pane-layouts` directory next to your config contains one
versioned JSON file per scope, named by a hash of the client name or of
the empty local scope. It stores the names you enter and pane geometry.
Use public labels. A layout never captures a profile, connection string,
credential, query, result, file path or column setting. Applying one does
not execute SQL. [Session snapshots](sessions.md) and [column layouts](columns.md)
have independent settings. A renamed client gets a separate scope. Reopen
profiles pinned to their previous client before managing presets.

Files are replaced atomically and limited to 32 KiB. On Unix the directory
and file are created with modes 0700 and 0600. On Windows protect the
config directory with account permissions. Invalid or inaccessible files
are left untouched. If a write fails, check directory permissions before
retrying. Close other writers before editing the same scope.

Remove the last preset in a scope to delete its file. To stop all pane
preset file access, disable the option and restart. To erase all saved
presets, close lazydb and delete only the `pane-layouts` directory.
